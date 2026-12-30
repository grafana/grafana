SELECT
    "group_name",
    "resource",
    "partition_key",
    "is_external",
    "scope"
    FROM embedding_collections
    WHERE "partition_key" = 'my_things_external'
    LIMIT 1
;
