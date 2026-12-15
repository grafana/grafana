SELECT u.id, u.uid, u.is_service_account
FROM `grafana`.`user` as u
  WHERE u.uid = 'some_uid'
