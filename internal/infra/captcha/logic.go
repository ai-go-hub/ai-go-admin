package captcha

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ai-go-hub/ai-go-admin/internal/infra/config"
	"github.com/ai-go-hub/ai-go-admin/internal/model"
	repoCommon "github.com/ai-go-hub/ai-go-admin/internal/repository/common"
	"github.com/ai-go-hub/ai-go-admin/pkg/random"

	"gorm.io/gorm"
)

// 逻辑验证码：不同于图片验证码，而是直接把随机验证码通过邮件、短信等渠道下发给用户，
// 也可以是其他需要分为多个步骤的程序逻辑验证码场景（如自动锁屏插件可注销用户令牌，只保留一个临时的逻辑验证码来恢复状态）；
// 记录与点选验证码共用 captchas 表，以 type 区分。
// 场景标识由使用方（业务方）自行定义，本包只按传入的场景隔离数据，
// 新增业务场景（改密码、换绑邮箱等）无需改动本包。

// TypeLogic 逻辑验证码类型
const TypeLogic = "logic"

// errLogicInvalid 逻辑验证码无效的统一错误，过期、不存在、错误均返回该文案
var errLogicInvalid = errors.New("验证码错误或已过期，请重新获取")

// errLogicTooMany 逻辑验证码错误次数已达上限
var errLogicTooMany = errors.New("验证码错误次数过多，请重新获取")

// logicInfo 逻辑验证码的附加信息，存放于 captchas.info
// 错误次数的记录直接复用 info 这一 text 列，不额外增加字段
type logicInfo struct {
	Attempts int `json:"attempts"`
}

// 逻辑验证码长度上限，防止调用方传入异常位数导致生成无意义的验证码
const maxLogicCodeLength = 32

// LogicOption 逻辑验证码生成参数
type LogicOption struct {
	Length   int    // 验证码位数，<=0 时取 captcha.logic.length
	AlphaNum bool   // true 为数字+大写字母混合（已去掉易混字符），false 为纯数字
	Code     string // 已生成好的验证码，非空时直接使用，忽略 Length 与 AlphaNum
	Expire   int    // 有效期（秒），<=0 时取 captcha.logic.expire
}

// CreateLogic 生成逻辑验证码并写入 captchas 表，返回明文验证码，明文不落库
//
// key 是验证码的槽位标识，由调用方拼装并保证唯一，建议写成「场景:标识」的形式，
// 例如 "user_register:foo@example.com"；不同场景用不同前缀即可互不覆盖。
// 位数、字符集、有效期由 opt 指定，未指定时取 captcha.logic 的默认值。
// 同一槽位重复生成会覆盖旧验证码；重发间隔、发送频次等发送侧策略不在此处实现，
// 由调用方（邮件、短信等渠道）自行控制。
func CreateLogic(ctx context.Context, key string, opt LogicOption) (string, error) {
	if strings.TrimSpace(key) == "" {
		return "", errors.New("验证码标识不能为空")
	}

	cfg := config.Get().Captcha.Logic
	repo := repoCommon.NewCaptchaRepository()
	now := time.Now()

	code, err := logicCode(cfg.Length, opt)
	if err != nil {
		return "", err
	}

	expire := opt.Expire
	if expire <= 0 {
		expire = cfg.Expire
	}

	hashedKey := logicKey(key)
	infoJSON, _ := json.Marshal(logicInfo{})
	record := &model.Captcha{
		Key:       hashedKey,
		Type:      TypeLogic,
		Code:      logicHash(hashedKey, code),
		Info:      string(infoJSON),
		ExpiredAt: now.Add(time.Duration(expire) * time.Second),
		CreatedAt: now,
	}
	// 覆盖写入用 upsert，避免同一槽位的并发请求撞上主键冲突
	if err := repo.SaveOrReplace(ctx, record); err != nil {
		return "", errors.New("验证码生成失败")
	}
	return code, nil
}

// CheckLogic 校验逻辑验证码，成功即作废；错误只累计次数，达到上限才作废
//
// 错误次数上限读取 captcha.logic.attempts，使手误不会立即逼迫用户重发，
// 同时把在线爆破的尝试次数限制在可忽略的量级；成功使用原子删除消费，并发重复校验只有一路能通过。
func CheckLogic(ctx context.Context, key, code string) error {
	repo := repoCommon.NewCaptchaRepository()
	hashedKey := logicKey(key)

	record, err := repo.GetByKey(ctx, hashedKey)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return errLogicInvalid
	}
	if err != nil {
		return errors.New("验证码校验失败，请稍后再试")
	}

	// 类型不符只可能来自数据异常，直接作废
	if record.Type != TypeLogic {
		_ = repo.DeleteByKey(ctx, hashedKey)
		return errLogicInvalid
	}

	if time.Now().After(record.ExpiredAt) {
		_ = repo.DeleteByKey(ctx, hashedKey)
		return errLogicInvalid
	}

	// 定长哈希比较使用常量时间实现，避免比较耗时差异被侧信道利用
	if subtle.ConstantTimeCompare([]byte(logicHash(hashedKey, normalizeCode(code))), []byte(record.Code)) != 1 {
		return recordLogicFailure(ctx, repo, record)
	}

	rows, err := repo.DeleteByKeyCounted(ctx, hashedKey, TypeLogic)
	if err != nil {
		return errors.New("验证码校验失败，请稍后再试")
	}
	if rows == 0 {
		return errLogicInvalid
	}
	return nil
}

// LogicIssuedAt 返回指定槽位最近一次生成验证码的时间，槽位不存在时 ok 为 false
//
// 注意此方法只暴露事实，不做任何频率判断：是否限制重发、间隔多长，由调用方（发送渠道）决定。
func LogicIssuedAt(ctx context.Context, key string) (issuedAt time.Time, ok bool, err error) {
	record, err := repoCommon.NewCaptchaRepository().GetByKey(ctx, logicKey(key))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	return record.CreatedAt, true, nil
}

// logicCode 按参数决定验证码明文值：调用方已生成则直接沿用，否则按位数与字符集生成
// 返回值已做大小写归一，写入与校验两侧保持一致
func logicCode(configLength int, opt LogicOption) (string, error) {
	if code := normalizeCode(opt.Code); code != "" {
		return code, nil
	}

	length := opt.Length
	if length <= 0 {
		length = configLength
	}
	if length < 1 || length > maxLogicCodeLength {
		return "", fmt.Errorf("验证码位数需在 1-%d 之间", maxLogicCodeLength)
	}

	charset := random.CharsetDigits
	if opt.AlphaNum {
		charset = random.CharsetAlnumUpperReadable
	}
	return random.String(length, charset), nil
}

// recordLogicFailure 记录一次校验失败，达到错误次数上限时作废验证码
func recordLogicFailure(ctx context.Context, repo *repoCommon.CaptchaRepository, record *model.Captcha) error {
	maxAttempts := max(config.Get().Captcha.Logic.Attempts, 1)

	// info 为空或历史数据解析失败时按 0 次处理
	var info logicInfo
	_ = json.Unmarshal([]byte(record.Info), &info)

	attempts := info.Attempts + 1
	if attempts >= maxAttempts {
		_ = repo.DeleteByKey(ctx, record.Key)
		return errLogicTooMany
	}

	info.Attempts = attempts
	infoJSON, _ := json.Marshal(info)

	// 限定 key + 密文，避免覆盖并发重建的新验证码；返回 0 行说明记录已变化，本次不计入
	rows, err := repo.UpdateInfoByCode(ctx, record.Key, record.Code, string(infoJSON))
	if err != nil {
		return errors.New("验证码校验失败，请稍后再试")
	}
	if rows == 0 {
		return errLogicInvalid
	}
	return fmt.Errorf("验证码错误，还可尝试 %d 次", maxAttempts-attempts)
}

// RevokeLogic 作废指定验证码，仅当库中记录仍对应该密文时才删除
//
// 用于验证码已生成但下发失败（如 SMTP 异常）的场景，
// 避免一次失败的发送长期占用该标识的重发间隔。
func RevokeLogic(ctx context.Context, key, code string) error {
	hashedKey := logicKey(key)
	return repoCommon.NewCaptchaRepository().
		DeleteByKeyAndCode(ctx, hashedKey, logicHash(hashedKey, normalizeCode(code)))
}

// logicKey 把调用方传入的槽位标识转换为落库的查询键
// 统一转小写并去首尾空白后再做 SHA-256：既能避免邮箱等明文信息落入 captchas 表，
// 也保证同一个邮箱的大小写写法命中同一条记录；输出 64 位十六进制，与 key 字段长度一致
func logicKey(key string) string {
	sum := sha256.Sum256([]byte("logic|" + strings.ToLower(strings.TrimSpace(key))))
	return hex.EncodeToString(sum[:])
}

// logicHash 生成验证码密文，密钥与查询键绑定，相同验证码在不同槽位下密文不同
func logicHash(key, code string) string {
	sum := sha256.Sum256([]byte(key + "|" + code))
	return hex.EncodeToString(sum[:])
}

// normalizeCode 统一验证码的大小写与空白
// 验证码是给人抄的，用户大小写输入不一致（手机自动大写、随手小写）不应判错，
// 因此生成、校验、撤销三处都以同一形式计算密文
func normalizeCode(code string) string {
	return strings.ToUpper(strings.TrimSpace(code))
}
