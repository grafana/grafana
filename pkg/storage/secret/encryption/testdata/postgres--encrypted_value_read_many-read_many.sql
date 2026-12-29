SELECT
  "namespace",
  "name",
  "version",
  "encrypted_data",
  "data_key_id",
  "created",
  "updated"
FROM
  "secret_encrypted_value"
WHERE
  "namespace" = 'ns' AND
  ("name", "version") IN (
    ('n1', 2),
    ('n2', 7)
  );
