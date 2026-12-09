SELECT
    "group_name",
    "resource",
    "partition_key",
    "is_external",
    "scope"
    FROM embedding_collections
    WHERE "group_name" = 'ext.example.com'
      AND "resource" = 'my-things'
    LIMIT 1
;
