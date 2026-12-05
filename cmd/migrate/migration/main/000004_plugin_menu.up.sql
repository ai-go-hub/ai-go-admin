-- 插件市场菜单与权限节点
-- 先插入父节点取得 id，子节点 pid 使用父节点 id 号
WITH parent AS (
    INSERT INTO "__PREFIX__admin_rules"
        ("pid", "type", "title", "name", "path", "icon", "open_type", "url", "component", "keepalive", "extend", "remark", "weigh", "status", "updated_at", "created_at")
    VALUES
        (NULL, 'menu', '插件市场', 'plugin', 'plugin', 'lucide-cpu', 'tab', '', '/src/views/admin/plugin/index.vue', 1, '', '', 996, 1, NOW(), NOW())
    ON CONFLICT ("name") DO NOTHING
    RETURNING "id"
),
resolved AS (
    SELECT COALESCE(
        (SELECT "id" FROM parent),
        (SELECT "id" FROM "__PREFIX__admin_rules" WHERE "name" = 'plugin')
    ) AS "id"
)
INSERT INTO "__PREFIX__admin_rules"
    ("pid", "type", "title", "name", "path", "icon", "open_type", "url", "component", "keepalive", "extend", "remark", "weigh", "status", "updated_at", "created_at")
SELECT r."id", v."type", v."title", v."name", v."path", v."icon", v."open_type", v."url", v."component", v."keepalive", v."extend", v."remark", v."weigh", v."status", NOW(), NOW()
FROM resolved r
CROSS JOIN (VALUES
    ('node', '查看',       'plugin/read',         '', '', '', '', '', 1, '', '', 0, 1),
    ('node', '安装',       'plugin/install',      '', '', '', '', '', 1, '', '', 0, 1),
    ('node', '卸载',       'plugin/uninstall',    '', '', '', '', '', 1, '', '', 0, 1),
    ('node', '上传',       'plugin/upload',      '', '', '', '', '', 1, '', '', 0, 1)
) AS v("type", "title", "name", "path", "icon", "open_type", "url", "component", "keepalive", "extend", "remark", "weigh", "status")
WHERE r."id" IS NOT NULL
ON CONFLICT ("name") DO NOTHING;

-- 调整 CRUD 代码生成菜单的排序权重，使其排在插件市场之后
UPDATE "__PREFIX__admin_rules"
SET "weigh" = 995, "updated_at" = NOW()
WHERE "name" = 'crud/crud';
