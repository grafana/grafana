SELECT o.org_id, u.id, u.uid, u.login, u.email, u.name,
  u.created, u.updated, u.is_service_account, u.is_disabled, u.is_admin,
  u.email_verified, u.is_provisioned, u.last_seen_at, o.role
  FROM {{ .Ident .UserTable }} as u JOIN {{ .Ident .OrgUserTable }} as o ON u.id = o.user_id
 WHERE o.org_id = {{ .Arg .Query.OrgID }}
   AND NOT u.is_service_account
{{ if .Query.UID }}
   AND u.uid = {{ .Arg .Query.UID }}
{{ end }}
{{ if .Query.ID }}
   AND u.id = {{ .Arg .Query.ID }}
{{ end }}
{{ if .Query.Email }}
{{ if .Query.FoldCase }}
   AND LOWER(u.email) = LOWER({{ .Arg .Query.Email }})
{{ else }}
   AND u.email = {{ .Arg .Query.Email }}
{{ end }}
{{ end }}
{{ if .Query.Login }}
{{ if .Query.FoldCase }}
   AND LOWER(u.login) = LOWER({{ .Arg .Query.Login }})
{{ else }}
   AND u.login = {{ .Arg .Query.Login }}
{{ end }}
{{ end }}
{{ if .Query.Pagination.Continue }}
   AND u.id >= {{ .Arg .Query.Pagination.Continue }}
{{ end }}
 ORDER BY u.id asc
 LIMIT {{ .Arg .Query.Pagination.Limit }}
