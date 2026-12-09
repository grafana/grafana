SELECT
    {{ .Ident "group_name"    | .Into .Response.GroupName }},
    {{ .Ident "resource"      | .Into .Response.Resource }},
    {{ .Ident "partition_key" | .Into .Response.PartitionKey }},
    {{ .Ident "is_external"   | .Into .Response.IsExternal }},
    {{ .Ident "scope"         | .Into .Response.Scope }}
    FROM embedding_collections
{{ if .PartitionKey }}
    WHERE {{ .Ident "partition_key" }} = {{ .Arg .PartitionKey }}
{{ else }}
    WHERE {{ .Ident "group_name" }} = {{ .Arg .GroupName }}
      AND {{ .Ident "resource" }} = {{ .Arg .Resource }}
{{ end }}
    LIMIT 1
;
