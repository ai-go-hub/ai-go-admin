package migrate

import (
	"io"
	"strings"

	"github.com/golang-migrate/migrate/v4/source"
)

// prefixDriver 包装 source.Driver，把 ReadUp / ReadDown 返回的 SQL 中的
// __PREFIX__ 占位符替换为配置的数据库表前缀
type prefixDriver struct {
	source.Driver
	prefix string
}

func (d *prefixDriver) ReadUp(version uint) (io.ReadCloser, string, error) {
	r, id, err := d.Driver.ReadUp(version)
	if err != nil {
		return nil, "", err
	}
	body, err := d.replace(r)
	if err != nil {
		return nil, "", err
	}
	return body, id, nil
}

func (d *prefixDriver) ReadDown(version uint) (io.ReadCloser, string, error) {
	r, id, err := d.Driver.ReadDown(version)
	if err != nil {
		return nil, "", err
	}
	body, err := d.replace(r)
	if err != nil {
		return nil, "", err
	}
	return body, id, nil
}

// replace 读出完整 SQL 并替换前缀；读取失败时返回错误，避免把截断/空内容当作迁移脚本执行
func (d *prefixDriver) replace(r io.ReadCloser) (io.ReadCloser, error) {
	data, err := io.ReadAll(r)
	_ = r.Close()
	if err != nil {
		return nil, err
	}
	replaced := strings.ReplaceAll(string(data), "__PREFIX__", d.prefix)
	return io.NopCloser(strings.NewReader(replaced)), nil
}
