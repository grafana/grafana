SELECT
  {{ .Ident "namespace" }},
  {{ .Ident "name" }},
  {{ .Ident "version" }},
  {{ .Ident "encrypted_data" }},
  {{ .Ident "data_key_id" }},
  {{ .Ident "created" }},
  {{ .Ident "updated" }}
FROM
  {{ .Ident "secret_encrypted_value" }}
WHERE
  {{ .Ident "namespace" }} = {{ .Arg .Namespace }} AND
  ({{ .Ident "name" }}, {{ .Ident "version" }}) IN (
    {{- $first := true }}
    {{- range $name, $version := .Versions }}
    {{- if not $first }},{{ end }}
    ({{ $.Arg $name }}, {{ $.Arg $version }})
    {{- $first = false }}
    {{- end }}
  );
