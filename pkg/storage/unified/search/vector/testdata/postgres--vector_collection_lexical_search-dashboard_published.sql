SELECT
    "uid",
    "title",
    "folder",
    "subresource",
    "content",
    "metadata",
    "rank"
    FROM (
    SELECT DISTINCT ON ("uid")
        "uid",
        "title",
        COALESCE("folder", '') AS "folder",
        "subresource",
        "content",
        "metadata",
        ts_rank_cd("ts", websearch_to_tsquery('english', 'cpu')) AS "rank"
    FROM embeddings
    WHERE "resource"  = 'dashboards'
    AND "namespace" = 'stacks-123'
    AND "model"     = 'text-embedding-005'
    AND ("metadata" IS NULL OR "metadata" ->> 'lifecycle' IS DISTINCT FROM 'draft')
    AND "ts" @@ websearch_to_tsquery('english', 'cpu')
    AND websearch_to_tsquery('english', 'cpu')::text ~ '(^|[ (&|])'''
    ORDER BY "uid", "rank" DESC
    ) AS best
    WHERE "rank" > 0
    ORDER BY "rank" DESC, "uid" ASC
    LIMIT 40
;
