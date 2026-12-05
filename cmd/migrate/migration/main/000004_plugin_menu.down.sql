-- 回滚插件管理菜单与权限节点
DELETE FROM "__PREFIX__admin_rules" WHERE "name" IN (
    'plugin',
    'plugin/read',
    'plugin/install',
    'plugin/uninstall',
    'plugin/upload'
);

-- 恢复 CRUD 代码生成菜单的排序权重（up 中由 996 调整为 995）
UPDATE "__PREFIX__admin_rules"
SET "weigh" = 996, "updated_at" = NOW()
WHERE "name" = 'crud/crud';
