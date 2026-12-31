package platform

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
)

// Connection checks, agent builds and deployments: Platform keeps the state, Runner and
// the agent team execute.

func (a *App) commerceCommand(w http.ResponseWriter, r *http.Request) error {
	if e := a.authorize(r, "owner"); e != nil {
		return e
	}
	return a.Config.Features.need(a.Config.Features.Commerce, "сборка и поставка агента")
}

func (a *App) deliveryReady() error {
	if a.Remote == nil || a.Remote.Delivery == nil {
		return fail(503, "DEPENDENCY_UNAVAILABLE", "Сервис сборки агентов не подключён")
	}
	return nil
}

const checkRecord = `SELECT coalesce(c.result,jsonb_build_object('state',CASE t.state WHEN 'queued' THEN 'queued' WHEN 'running' THEN 'running' ELSE 'failed' END,'stage','queued'))||jsonb_build_object('id',c.id)
	FROM connection_checks c JOIN tasks t ON t.id=c.task_id WHERE c.project_id=$1 AND c.id=$2`

func (a *App) checkAgent(w http.ResponseWriter, r *http.Request) (any, error) {
	if e := a.authorize(r, "owner"); e != nil {
		return nil, e
	}
	if e := a.Config.Features.need(a.Config.Features.Probes, "проверка подключения"); e != nil {
		return nil, e
	}
	if a.Remote == nil || a.Remote.Connection == nil {
		return nil, fail(503, "DEPENDENCY_UNAVAILABLE", "Проверка подключения временно недоступна")
	}
	o, e := input(w, r)
	if e != nil {
		return nil, e
	}
	ctx, p := r.Context(), r.PathValue("project_id")
	resource, version := r.PathValue("resource_id"), r.PathValue("version_id")
	if !validID(resource) || !validID(version) {
		return nil, notFound()
	}
	v, e := a.version(ctx, p, resource, version)
	if e != nil {
		return nil, e
	}
	d := sub(v, "definition")
	if str(v, "kind") != "agent" {
		return nil, notFound()
	}
	if str(v, "status") != "published" {
		return nil, fail(409, "VERSION_NOT_PUBLISHED", "Сначала опубликуйте версию агента")
	}
	if str(d, "adapter") != "http-json-v1" {
		return nil, invalidAt("/version_id", "AGENT_ADAPTER", "Проверка доступна только для http-json-v1")
	}
	if e = a.Config.ValidateEndpoint(ctx, str(d, "endpoint")); e != nil {
		return nil, e
	}
	return a.command(w, r, o, 202, func(tx pgx.Tx) (Object, error) {
		if e := requireRole(ctx, tx, p, actor(ctx).ID, "owner"); e != nil {
			return nil, e
		}
		id := ID()
		call := Object{"agent_version_id": version, "endpoint": d["endpoint"], "adapter": "http-json-v1", "timeout_ms": integer(d, "request_timeout_ms", 30000)}
		if e := validateComponent("ConnectionInput", call); e != nil {
			return nil, e
		}
		task, e := a.enqueueTask(ctx, tx, taskSpec{project: p, service: "connection", operation: "Check", object: id, input: call, context: Object{"credential_ref": d["credential_ref"]}, deadlineSeconds: 60})
		if e != nil {
			return nil, e
		}
		if _, e = tx.Exec(ctx, "INSERT INTO connection_checks(id,project_id,agent_version_id,task_id,requested_by) VALUES($1,$2,$3,$4,$5)", id, p, version, task, actor(ctx).ID); e != nil {
			return nil, e
		}
		return record(ctx, tx, checkRecord, p, id)
	})
}

func (a *App) getConnectionCheck(w http.ResponseWriter, r *http.Request) (any, error) {
	return a.projectRecord(r, "", checkRecord)
}

// projectRecord reads one object after the role check.
func (a *App) projectRecord(r *http.Request, role, sql string) (any, error) {
	if e := a.authorize(r, role); e != nil {
		return nil, e
	}
	id, e := pk(r, "id")
	if e != nil {
		return nil, e
	}
	return record(r.Context(), a.DB.Pool, sql, r.PathValue("project_id"), id)
}

const buildRecord = `SELECT jsonb_strip_nulls(jsonb_build_object('id',b.id,'state',CASE t.state WHEN 'queued' THEN 'queued' WHEN 'running' THEN 'building' WHEN 'completed' THEN 'ready' ELSE 'failed' END,'settings',b.settings,'agent_version_id',b.agent_version_id,'build_sha256',b.build_sha256,'error',t.error))
	FROM agent_builds b JOIN tasks t ON t.id=b.task_id WHERE b.project_id=$1 AND b.id=$2`

func (a *App) requestBuild(w http.ResponseWriter, r *http.Request) (any, error) {
	if e := a.commerceCommand(w, r); e != nil {
		return nil, e
	}
	if e := a.deliveryReady(); e != nil {
		return nil, e
	}
	o, e := input(w, r)
	if e != nil {
		return nil, e
	}
	ctx, p := r.Context(), r.PathValue("project_id")
	if ref := str(o, "provider_credential_ref"); ref != "" {
		if e = a.credentialValid(ctx, p, ref); e != nil {
			return nil, invalidAt("/provider_credential_ref", "UNKNOWN_CREDENTIAL", "Credential отсутствует или отозван")
		}
	}
	if extra := missing(stringsOf(o["confirm_actions"]), stringsOf(o["allowed_tools"])); len(extra) > 0 {
		return nil, invalidAt("/confirm_actions", "TOOL_NOT_ALLOWED", "Подтверждение указано для неразрешённого инструмента "+extra[0])
	}
	return a.command(w, r, o, 202, func(tx pgx.Tx) (Object, error) {
		if e := requireRole(ctx, tx, p, actor(ctx).ID, "owner"); e != nil {
			return nil, e
		}
		id, revision := revisionRef(o, "brief")
		brief, e := loadBrief(ctx, tx, p, id, revision)
		if e != nil {
			return nil, e
		}
		if str(brief, "state") != "submitted" {
			return nil, fail(409, "BRIEF_NOT_SUBMITTED", "Сначала отправьте описание")
		}
		documents := []string{}
		for _, source := range objects(sub(brief, "content")["sources"]) {
			documents = append(documents, str(source, "document_id"))
		}
		if unknown := missing(stringsOf(o["knowledge_ids"]), documents); len(unknown) > 0 {
			return nil, invalidAt("/knowledge_ids", "UNKNOWN_DOCUMENT", "Документ отсутствует в источниках описания: "+unknown[0])
		}
		build := ID()
		task, e := a.enqueueTask(ctx, tx, taskSpec{project: p, service: "delivery", operation: "Build", object: build, input: o, context: Object{"credential_ref": o["provider_credential_ref"]}, deadlineSeconds: 1800})
		if e != nil {
			return nil, e
		}
		if _, e = tx.Exec(ctx, "INSERT INTO agent_builds(id,project_id,settings,task_id,requested_by) VALUES($1,$2,$3,$4,$5)", build, p, encode(o), task, actor(ctx).ID); e != nil {
			return nil, e
		}
		return record(ctx, tx, buildRecord, p, build)
	})
}

func (a *App) getBuild(w http.ResponseWriter, r *http.Request) (any, error) {
	return a.projectRecord(r, "owner", buildRecord)
}

// taskCredential decrypts a secret only for the duration of one call.
func (a *App) taskCredential(ctx context.Context, t task) ([]byte, error) {
	ref := str(t.context, "credential_ref")
	if ref == "" {
		return nil, nil
	}
	var cipher []byte
	e := a.DB.Pool.QueryRow(ctx, "SELECT ciphertext FROM credentials WHERE id=$1 AND project_id=$2 AND revoked_at IS NULL", ref, t.project).Scan(&cipher)
	if errors.Is(e, pgx.ErrNoRows) {
		return nil, &remoteError{issue: issue{"CREDENTIAL_REVOKED", "/credential_ref", "Credential отозван"}}
	}
	if e != nil {
		return nil, e
	}
	plain, e := decrypt(a.Config.MasterKey, cipher)
	return []byte(plain), e
}

func (a *App) deliveryResult(ctx context.Context, t task, o Object) (taskApply, *issue, error) {
	component := map[string]string{"Check": "ConnectionCheck", "Build": "BuildReceipt", "Provision": "ReleaseReceipt", "Revoke": "Receipt"}[t.operation]
	if problem, e := checkOutput(component, o); problem != nil || e != nil {
		return nil, problem, e
	}
	wrong := func(path, message string) (taskApply, *issue, error) {
		return nil, &issue{"INVALID_PROVIDER_RESPONSE", path, message}, nil
	}
	endpoint := func() (*issue, error) {
		e := a.Config.ValidateEndpoint(ctx, str(o, "endpoint"))
		var api *APIError
		if errors.As(e, &api) {
			return &issue{"ENDPOINT_REJECTED", "/endpoint", api.Message}, nil
		}
		return nil, e
	}
	switch t.operation {
	case "Check":
		if str(o, "id") != t.object || !contains([]string{"passed", "failed"}, str(o, "state")) {
			return wrong("/state", "Проверка вернула незавершённый или чужой результат")
		}
		return func(ctx context.Context, tx pgx.Tx) (string, int, error) {
			_, e := tx.Exec(ctx, "UPDATE connection_checks SET result=$2 WHERE id=$1", t.object, encode(o))
			return "", 0, e
		}, nil, nil
	case "Build":
		if problem, e := endpoint(); problem != nil || e != nil {
			return nil, problem, e
		}
		d := Object{"schema_version": 1, "adapter": o["adapter"], "endpoint": o["endpoint"], "request_timeout_ms": 30000}
		if e := ValidateDefinition("agent", d); e != nil {
			return wrong("/endpoint", "Из результата сборки нельзя создать версию агента")
		}
		_, sha, e := canonical(d)
		if e != nil {
			return nil, nil, e
		}
		return func(ctx context.Context, tx pgx.Tx) (string, int, error) {
			resource, version := ID(), ID()
			if _, e := tx.Exec(ctx, "INSERT INTO resources(id,project_id,kind,title) VALUES($1,$2,'agent',$3)", resource, t.project, "Сборка "+t.object[:8]); e != nil {
				return "", 0, e
			}
			if _, e := tx.Exec(ctx, "INSERT INTO versions(id,project_id,parent_id,kind,version_number,status,definition,definition_sha256,published_at) VALUES($1,$2,$3,'agent',1,'published',$4,$5,now())", version, t.project, resource, encode(d), sha); e != nil {
				return "", 0, e
			}
			if _, e := tx.Exec(ctx, "UPDATE agent_builds SET build_sha256=$2,agent_version_id=$3 WHERE id=$1", t.object, o["build_sha256"], version); e != nil {
				return "", 0, e
			}
			return "", 0, audit(ctx, tx, t.project, t.actor, "build.completed", t.object)
		}, nil, nil
	case "Provision":
		if str(o, "build_sha256") != str(obj(t.input), "build_sha256") {
			return wrong("/build_sha256", "Размещена другая сборка")
		}
		if str(obj(t.input), "hosting") == "cloud" {
			if str(o, "endpoint") == "" {
				return wrong("/endpoint", "Облачное размещение не вернуло адрес")
			}
			if problem, e := endpoint(); problem != nil || e != nil {
				return nil, problem, e
			}
		} else if str(o, "package_sha256") == "" {
			return wrong("/package_sha256", "Локальная поставка не вернула хеш пакета")
		}
		return func(ctx context.Context, tx pgx.Tx) (string, int, error) {
			_, e := tx.Exec(ctx, "UPDATE deployments SET state='active',endpoint=$2,package_sha256=$3 WHERE id=$1 AND state='provisioning'", t.object, o["endpoint"], o["package_sha256"])
			if e != nil {
				return "", 0, e
			}
			return "", 0, audit(ctx, tx, t.project, t.actor, "deployment.active", t.object)
		}, nil, nil
	}
	return func(ctx context.Context, tx pgx.Tx) (string, int, error) {
		return "", 0, audit(ctx, tx, t.project, t.actor, "deployment.revocation_confirmed", t.object)
	}, nil, nil
}

// failRemoteObject shows the failure on the object the user is looking at. A build takes
// its state from the task directly.
func failRemoteObject(ctx context.Context, tx pgx.Tx, t task, problem issue) error {
	var e error
	switch t.operation {
	case "Check":
		_, e = tx.Exec(ctx, "UPDATE connection_checks SET result=$2 WHERE id=$1 AND result IS NULL", t.object, encode(Object{"id": t.object, "state": "failed", "stage": "queued", "error": problem.object()}))
	case "Provision":
		_, e = tx.Exec(ctx, "UPDATE deployments SET state='failed',error=$2 WHERE id=$1 AND state='provisioning'", t.object, encode(problem.object()))
	}
	return e
}
