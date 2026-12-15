-- name: Versions :many
SELECT version FROM schema_versions ORDER BY version;

-- name: RecordVersion :exec
INSERT INTO schema_versions(version) VALUES (?);

-- name: InitAdmin :execrows
INSERT INTO accounts(username, password_hash, role)
SELECT ?, ?, 'admin' WHERE NOT EXISTS (SELECT 1 FROM accounts);

-- name: ActiveAccount :one
SELECT * FROM accounts WHERE username = ? AND disabled = 0;

-- name: SetPassword :execrows
UPDATE accounts SET password_hash = sqlc.arg(password_hash) WHERE id = sqlc.arg(id) AND password_hash = sqlc.arg(previous_hash) AND role = sqlc.arg(role) AND disabled = 0;

-- name: RevokeAll :exec
DELETE FROM sessions WHERE account_id = ?;

-- name: Revoke :exec
DELETE FROM sessions WHERE digest = ?;

-- name: AddSession :exec
INSERT INTO sessions(digest, account_id, created_at, last_seen, idle_ns, lifetime_ns) VALUES (?, ?, ?, ?, ?, ?);

-- name: TightenSessions :exec
UPDATE sessions SET idle_ns = min(idle_ns, CAST(sqlc.arg(idle_ns) AS INTEGER)), lifetime_ns = min(lifetime_ns, CAST(sqlc.arg(lifetime_ns) AS INTEGER))
WHERE idle_ns > CAST(sqlc.arg(idle_ns) AS INTEGER) OR lifetime_ns > CAST(sqlc.arg(lifetime_ns) AS INTEGER);

-- name: SessionAccount :one
SELECT accounts.* FROM accounts JOIN sessions ON accounts.id = sessions.account_id
WHERE digest = ? AND disabled = 0 AND created_at + lifetime_ns > CAST(sqlc.arg(now_ns) AS INTEGER)
AND last_seen + idle_ns > CAST(sqlc.arg(now_ns) AS INTEGER);

-- name: Touch :exec
UPDATE sessions SET last_seen = ? WHERE digest = ?;

-- name: Prune :exec
DELETE FROM sessions WHERE created_at + lifetime_ns <= CAST(sqlc.arg(now_ns) AS INTEGER)
OR last_seen + idle_ns <= CAST(sqlc.arg(now_ns) AS INTEGER);

-- name: ListAccounts :many
SELECT id, username, role, disabled FROM accounts ORDER BY username;

-- name: AccountByName :one
SELECT id, username, role, disabled FROM accounts WHERE username = ?;

-- name: AddAccount :execrows
INSERT INTO accounts(id, username, password_hash, role) VALUES (?, ?, ?, ?) ON CONFLICT(username) DO NOTHING;

-- name: UpdateAccount :exec
UPDATE accounts SET role = ?, disabled = ? WHERE id = ?;

-- name: DeleteAccount :exec
DELETE FROM accounts WHERE id = ?;

-- name: CountAdmins :one
SELECT count(*) FROM accounts WHERE disabled = 0 AND role = 'admin';

-- name: RecordAudit :exec
INSERT INTO audit_events(actor, action, target, result, created_at) VALUES (?, ?, ?, ?, ?);

-- name: ListAudit :many
SELECT id, actor, action, target,
       CAST(CASE WHEN action IN ('replacementEvidence', 'expansionEvidence') THEN 'recorded' ELSE result END AS TEXT) AS result,
       created_at
FROM audit_events WHERE id < ? ORDER BY id DESC LIMIT 50;

-- name: StartScan :exec
INSERT INTO operations (id, kind, status, progress, result, updated_at) VALUES (?, 'scan', 'running', 0, 'pending', ?);

-- name: UpdateScan :execrows
UPDATE operations SET status = sqlc.arg(status), progress = max(progress, CAST(sqlc.arg(progress) AS INTEGER)), result = sqlc.arg(result), updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id) AND kind = 'scan' AND status = sqlc.arg(previous);

-- name: ScanStatus :one
SELECT status FROM operations WHERE kind = 'scan' AND id = ?;

-- name: ListScans :many
SELECT * FROM operations WHERE kind IN ('scan','permissions')
AND (CAST(sqlc.arg(cursor) AS TEXT) = '' OR rowid < (SELECT rowid FROM operations WHERE id = sqlc.arg(cursor)))
ORDER BY rowid DESC LIMIT 50;

-- name: RecoverOperations :exec
UPDATE operations SET
status = CASE WHEN progress IN (0, 50) AND result = 'pending' THEN 'interrupted' ELSE 'unknown' END,
result = CASE WHEN progress IN (0, 50) AND result = 'pending' THEN 'interrupted' ELSE 'unknown' END, updated_at = ?
WHERE kind = 'scan' AND status IN ('running', 'cancelling');

-- name: Navigation :many
SELECT l.*, f.link_id FROM app_links l
LEFT JOIN favorites f ON l.id = f.link_id AND f.account_id = ?
ORDER BY l.group_name, l.position, l.name, l.id;

-- name: AccessMode :one
SELECT mode FROM access_modes WHERE account_id = ?;

-- name: SetMode :exec
INSERT INTO access_modes(account_id, mode) VALUES (?, ?)
ON CONFLICT(account_id) DO UPDATE SET mode = excluded.mode;

-- name: Favorite :execrows
INSERT INTO favorites(account_id, link_id) SELECT ?, id FROM app_links WHERE id = ?
ON CONFLICT(account_id, link_id) DO NOTHING;

-- name: Unfavorite :execrows
DELETE FROM favorites WHERE account_id = ? AND link_id = ?;

-- name: CreateLink :exec
INSERT INTO app_links (name, icon, description, group_name, position, internal, external, id)
VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdateLink :execrows
UPDATE app_links SET name=?, icon=?, description=?, group_name=?, position=?, internal=?, external=? WHERE id=?;

-- name: DeleteLink :execrows
DELETE FROM app_links WHERE id=?;

-- name: Sampling :one
SELECT active_seconds, idle_seconds FROM sampling_policy WHERE id = 1;

-- name: SetSampling :exec
INSERT INTO sampling_policy (id, active_seconds, idle_seconds) VALUES (1, ?, ?)
ON CONFLICT(id) DO UPDATE SET active_seconds = excluded.active_seconds, idle_seconds = excluded.idle_seconds;

-- name: HistoryPolicy :one
SELECT retention_days, disabled FROM history_policy WHERE id = 1;

-- name: SetHistoryPolicy :exec
INSERT INTO history_policy (id, retention_days, disabled) VALUES (1, ?, ?)
ON CONFLICT(id) DO UPDATE SET retention_days = excluded.retention_days, disabled = excluded.disabled;

-- name: AddNotification :one
INSERT INTO notifications(created_at,content,audience) VALUES(?,?,?) RETURNING id;

-- name: DistributeNotification :execrows
INSERT INTO notification_receipts(account_id,notification_id)
SELECT a.id,n.id FROM accounts a JOIN notifications n ON n.id=?
WHERE a.disabled=0 AND (n.audience='all' OR a.role='admin');

-- name: AddDelivery :exec
INSERT INTO deliveries(created_at,channel,result,reason) VALUES(?,?,?,?);

-- name: ListDeliveries :many
SELECT deliveries.*,CAST(coalesce(phase,'') AS TEXT) AS phase,CAST(coalesce(summary,'') AS TEXT) AS summary,CAST(coalesce(suppression,'') AS TEXT) AS suppression,CAST(coalesce(instance,0) AS INTEGER) AS instance,CAST(coalesce(trial,0) AS INTEGER) AS trial FROM deliveries LEFT JOIN alert_details ON delivery=id LEFT JOIN delivery_instances ON delivery_id=id WHERE created_at>=? AND id<? ORDER BY id DESC LIMIT 50;

-- name: ListInbox :many
SELECT n.id,n.created_at,n.content,r.seen FROM notification_receipts r JOIN notifications n ON n.id=r.notification_id
WHERE r.account_id=? AND n.created_at>=? AND n.id<? AND (n.audience='all' OR sqlc.arg(role)='admin')
ORDER BY n.id DESC LIMIT 50;

-- name: CountUnread :one
SELECT count(*) FROM notification_receipts r JOIN notifications n ON n.id=r.notification_id
WHERE r.account_id=? AND n.created_at>=? AND (n.audience='all' OR sqlc.arg(role)='admin') AND r.seen=0;

-- name: MarkRead :execrows
UPDATE notification_receipts SET seen=1 WHERE account_id=? AND notification_id=? AND notification_id IN
(SELECT id FROM notifications WHERE created_at>=? AND (audience='all' OR sqlc.arg(role)='admin'));

-- name: PruneNotifications :exec
DELETE FROM notifications WHERE created_at<?;

-- name: PruneDeliveries :exec
DELETE FROM deliveries WHERE created_at<?;

-- name: Channels :many
SELECT id,kind,enabled FROM channels ORDER BY id DESC;

-- name: Channel :one
SELECT * FROM channels WHERE id=?;

-- name: CreateChannel :one
INSERT INTO channels(kind,config) VALUES(?,?) RETURNING id;

-- name: EnableChannel :exec
UPDATE channels SET enabled=? WHERE id=?;

-- name: DeleteChannel :exec
DELETE FROM channels WHERE id=?;

-- name: AddInstanceDelivery :exec
INSERT INTO delivery_instances(delivery_id,instance,trial) VALUES(last_insert_rowid(),?,?);

-- name: SaveRun :exec
INSERT INTO task_runs(timer,service,invocation,started,ended,result,exit_code)
VALUES(?,?,?,?,?,?,?)
ON CONFLICT(timer,service,invocation) DO UPDATE SET
 started=CASE WHEN started=0 THEN excluded.started ELSE started END,
 ended=max(ended,excluded.ended),
 result=CASE WHEN result='stopped' OR excluded.result='unknown' THEN result ELSE excluded.result END,
 exit_code=coalesce(excluded.exit_code,exit_code)
WHERE (started=0 AND excluded.started>0) OR ended<excluded.ended
 OR (exit_code IS NULL AND excluded.exit_code IS NOT NULL)
 OR (result='unknown' AND excluded.result!='unknown') OR (result!='stopped' AND excluded.result='stopped');

-- name: TaskRuns :many
SELECT * FROM task_runs WHERE timer=? AND (sqlc.arg(target)='' OR service=sqlc.arg(target)) AND max(started,ended)>=sqlc.arg(cutoff)
ORDER BY max(started,ended) DESC, invocation LIMIT 501;

-- name: ExpireRuns :exec
DELETE FROM task_runs WHERE max(started,ended)<sqlc.arg(cutoff);

-- name: MarkLogs :exec
UPDATE task_runs SET has_logs=1 WHERE timer=? AND service=? AND invocation=? AND has_logs=0;

-- name: RunForLogs :one
SELECT * FROM task_runs WHERE timer=? AND invocation=? AND max(started,ended)>=sqlc.arg(cutoff);

-- name: AlertPolicy :one
SELECT policy FROM alert_policy WHERE id=1;

-- name: SaveAlertPolicy :exec
INSERT INTO alert_policy(id,policy) VALUES(1,?) ON CONFLICT(id) DO UPDATE SET policy=excluded.policy;

-- name: AlertDetail :exec
INSERT INTO alert_details(delivery,summary,suppression,phase) VALUES(last_insert_rowid(),?,?,?);

-- name: PendingFailures :many
SELECT CAST(min(timer) AS TEXT) AS timer,service,invocation FROM task_runs AS r
WHERE result='failed' AND ended>=sqlc.arg(since) AND ended<=sqlc.arg(until)
AND NOT EXISTS (SELECT 1 FROM alert_runs a WHERE a.service=r.service AND a.invocation=r.invocation)
GROUP BY service,invocation ORDER BY min(ended),min(timer),invocation;

-- name: ClaimFailure :exec
INSERT INTO alert_runs(timer,service,invocation) VALUES(?,?,?);

-- name: NextAlert :one
SELECT delivery,summary,instance FROM alert_details JOIN delivery_instances ON delivery_id=delivery
WHERE phase='pending' ORDER BY delivery LIMIT 1;

-- name: AlertPhase :exec
UPDATE alert_details SET phase=?, suppression=? WHERE delivery=?;

-- name: FinishAlert :exec
UPDATE deliveries SET result=?,reason=? WHERE id=?;

-- name: CancelPendingAlerts :exec
UPDATE alert_details SET phase='',suppression='disabled'
WHERE phase='pending' AND delivery IN (SELECT delivery_id FROM delivery_instances WHERE instance=?);

-- name: LatestReplacement :one
SELECT a.target, a.created_at FROM audit_events a
WHERE a.action = 'replaceDisk' AND a.result = 'pending'
  AND instr(a.target, CAST(sqlc.arg(prefix) AS TEXT)) = 1
  AND NOT EXISTS (
    SELECT 1 FROM audit_events b WHERE b.id > a.id AND b.action = a.action
      AND b.target = a.target AND b.result NOT IN ('accepted', 'unknown')
  )
ORDER BY a.id DESC LIMIT 1;

-- name: ReplacementEvidence :one
SELECT result FROM audit_events WHERE action = 'replacementEvidence' AND target = ?
ORDER BY id DESC LIMIT 1;

-- name: SnapshotEvidence :many
SELECT DISTINCT action, target FROM audit_events
WHERE action IN ('snapshotCreated', 'externalSnapshotCreated') AND result = 'success';

-- name: SnapshotReviewEvidence :many
SELECT DISTINCT action, target FROM audit_events
WHERE action IN ('snapshotVerified', 'snapshotCreated', 'externalSnapshotCreated') AND result = 'success';

-- name: ProtectionRun :one
WITH retained AS (
    SELECT started, ended, result, invocation FROM task_runs
    WHERE timer=? AND service=? AND max(started,ended)>=sqlc.arg(cutoff)
)
SELECT started, ended, result,
       CAST(coalesce((SELECT max(ended) FROM retained WHERE result='success'),0) AS INTEGER) AS success
FROM retained ORDER BY max(started,ended) DESC, invocation LIMIT 1;

-- name: StartPermissions :exec
INSERT INTO operations (id, kind, status, progress, result, updated_at) VALUES (?, 'permissions', 'running', 0, ?, ?);

-- name: UpdatePermissions :execrows
UPDATE operations SET status = ?, progress = ?, result = ?, updated_at = ?
WHERE kind = 'permissions' AND id = ? AND status IN ('running','cancelling');

-- name: RecoverPermissions :exec
UPDATE operations SET status = 'unknown', updated_at = ?
WHERE kind = 'permissions' AND status IN ('running','cancelling');

-- name: Dashboard :one
SELECT layout FROM dashboard_layouts WHERE account_id = ?;

-- name: SetDashboard :exec
INSERT INTO dashboard_layouts(account_id, layout) VALUES (?, ?)
ON CONFLICT(account_id) DO UPDATE SET layout = excluded.layout;

-- name: ResetDashboard :exec
DELETE FROM dashboard_layouts WHERE account_id = ?;

-- name: RecentFailures :many
SELECT timer, ended FROM task_runs
WHERE result='failed' AND ended>=sqlc.arg(cutoff) AND ended<=sqlc.arg(now_ms)
ORDER BY ended DESC, timer, service, invocation LIMIT 5;

-- name: FileRoots :many
SELECT * FROM file_roots ORDER BY path;

-- name: FileRoot :one
SELECT * FROM file_roots WHERE path=?;

-- name: AddFileRoot :exec
INSERT INTO file_roots(path,revision,proof,defaults_json) VALUES(?,?,?,?);

-- name: RemoveFileRoot :exec
DELETE FROM file_roots WHERE path=?;

-- name: PoolCreationExpiry :one
SELECT CAST(min(created_at + lifetime_ns, last_seen + idle_ns) AS INTEGER) AS expires_at
FROM sessions JOIN accounts ON accounts.id = sessions.account_id
WHERE digest = ? AND accounts.id = ? AND disabled = 0 AND role = 'admin';

-- name: ExpansionEvidence :one
SELECT result FROM audit_events WHERE action = 'expansionEvidence' AND target = ?
ORDER BY id DESC LIMIT 1;
