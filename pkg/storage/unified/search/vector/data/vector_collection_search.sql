SELECT
    {{ .Ident "uid" | .Into .Response.UID }},
    {{ .Ident "title" | .Into .Response.Title }},
    {{ .Ident "subresource" | .Into .Response.Subresource }},
    {{ .Ident "content" | .Into .Response.Content }},
    {{ .Ident "embedding" }} <=> {{ .Arg .QueryEmbedding }} AS {{ .Ident "score" | .Into .Response.Score }},
    COALESCE({{ .Ident "folder" }}, '') AS {{ .Ident "folder" | .Into .Response.Folder }},
    {{ .Ident "metadata" | .Into .Response.Metadata }}
    FROM embeddings
    WHERE {{ .Ident "resource" }}  = {{ .Arg .Resource }}
    AND {{ .Ident "namespace" }} = {{ .Arg .Namespace }}
    AND {{ .Ident "model" }}     = {{ .Arg .Model }}
    {{ if eq .DashboardLifecycle "published" }}
    AND ({{ .Ident "metadata" }} IS NULL OR {{ .Ident "metadata" }} ->> 'lifecycle' IS DISTINCT FROM 'draft')
    {{ else if eq .DashboardLifecycle "draft" }}
    AND {{ .Ident "metadata" }} ->> 'lifecycle' = 'draft'
    {{ end }}
    {{ if .UIDFilter }}
    AND {{ .Ident "uid" }} IN ({{ .ArgList .UIDFilterSlice }})
    {{ end }}
    {{ if .FolderFilter }}
    AND {{ .Ident "folder" }} IN ({{ .ArgList .FolderFilterSlice }})
    {{ end }}
    {{ range .MetadataFilterGroups }}
    AND ({{ range $i, $j := .JSONs }}{{ if $i }} OR {{ end }}{{ $.Ident "metadata" }} @> {{ $.Arg $j }}{{ end }})
    {{ end }}
    ORDER BY {{ .Ident "embedding" }} <=> {{ .Arg .QueryEmbedding }}
    LIMIT {{ .Arg .Limit }}
;
