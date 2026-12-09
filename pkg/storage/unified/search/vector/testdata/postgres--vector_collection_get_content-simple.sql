SELECT
    "subresource",
    "content",
    "title",
    "metadata",
    COALESCE("folder", '') AS "folder"
    FROM embeddings
    WHERE "resource"  = 'dashboards'
    AND "namespace" = 'stacks-123'
    AND "model"     = 'text-embedding-005'
    AND "uid"       = 'abc-uid'
;
