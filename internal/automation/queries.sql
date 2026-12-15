-- name: get-enabled-rules
select
    id,
    name,
    type,
    events,
    rules,
    execution_mode
from automation_rules where enabled is TRUE ORDER BY weight ASC;

-- name: get-all
SELECT id, created_at, updated_at, "name", COALESCE(description, '') AS description, "type", rules, events, enabled, weight, execution_mode from automation_rules where type = $1 ORDER BY weight ASC;

-- name: get-rule
SELECT id, created_at, updated_at, "name", COALESCE(description, '') AS description, "type", rules, events, enabled, weight, execution_mode from automation_rules where id = $1;

-- name: update-rule
UPDATE automation_rules SET name=$2, description=$3, type=$4, events=$5,
 rules=$6, enabled=$7, updated_at=now() WHERE id=$1 RETURNING *;

-- name: insert-rule
INSERT into automation_rules (name, description, type, events, rules, enabled)
values ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: delete-rule
delete from automation_rules where id = $1;

-- name: toggle-rule
UPDATE automation_rules 
SET enabled = NOT enabled, updated_at = NOW() 
WHERE id = $1
RETURNING id, created_at, updated_at, "name", COALESCE(description, '') AS description, "type", rules, events, enabled, weight, execution_mode;

-- name: update-rule-weight
UPDATE automation_rules
SET weight = $2, updated_at = NOW()
WHERE id = $1;

-- name: update-rule-execution-mode
UPDATE automation_rules
SET execution_mode = $2, updated_at = NOW()
WHERE type = $1;
