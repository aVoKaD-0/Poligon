package platform

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/jackc/pgx/v5"
)

const saleRecord = "SELECT jsonb_strip_nulls(jsonb_build_object('id',s.id,'revision',s.revision,'offer',s.offer,'acceptance',s.acceptance,'payment',s.payment,'reason',s.reason)) FROM sales s WHERE s.project_id=$1"

func loadSale(ctx context.Context, q Queryer, project, id string) (Object, error) {
	if !validID(id) {
		return nil, notFound()
	}
	return record(ctx, q, saleRecord+" AND s.id=$2", project, id)
}

// isOperator is true only for a person who was assigned to the project from outside. A
// project member can never confirm a payment for the same project.
func isOperator(ctx context.Context, q Queryer, project, user string) (bool, error) {
	var ok bool
	e := q.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM operator_assignments o WHERE o.project_id=$1 AND o.user_id=$2 AND NOT EXISTS(SELECT 1 FROM project_members m WHERE m.project_id=o.project_id AND m.user_id=o.user_id))", project, user).Scan(&ok)
	return ok, e
}

func (a *App) operator(r *http.Request) error {
	p := r.PathValue("project_id")
	if !validID(p) {
		return notFound()
	}
	ok, e := isOperator(r.Context(), a.DB.Pool, p, actor(r.Context()).ID)
	if e != nil {
		return e
	}
	if !ok {
		if e = a.authorize(r, ""); e != nil {
			return e
		}
		return fail(403, "FORBIDDEN", "Действие доступно только назначенному оператору")
	}
	return a.Config.Features.need(a.Config.Features.Commerce, "заказы")
}

func (a *App) saleReader(r *http.Request) error {
	if p := r.PathValue("project_id"); validID(p) {
		if ok, e := isOperator(r.Context(), a.DB.Pool, p, actor(r.Context()).ID); ok || e != nil {
			return e
		}
	}
	return a.authorize(r, "owner")
}

func (a *App) listSales(w http.ResponseWriter, r *http.Request) (any, error) {
	if e := a.saleReader(r); e != nil {
		return nil, e
	}
	items, e := records(r.Context(), a.DB.Pool, saleRecord+" ORDER BY s.created_at DESC,s.id LIMIT 1000", r.PathValue("project_id"))
	return Object{"items": items}, e
}

func (a *App) getSale(w http.ResponseWriter, r *http.Request) (any, error) {
	if e := a.saleReader(r); e != nil {
		return nil, e
	}
	v, e := loadSale(r.Context(), a.DB.Pool, r.PathValue("project_id"), r.PathValue("id"))
	if e == nil {
		writeCommand(w, &commandResult{200, v})
	}
	return nil, e
}

// checkSaleRuns accepts only finished, passed runs of exactly this build.
func checkSaleRuns(ctx context.Context, q Queryer, project, agent string, runs []string) error {
	for _, id := range runs {
		v, e := getRun(ctx, q, project, id)
		if e != nil {
			return invalidAt("/run_ids", "UNKNOWN_RUN", "Проверка не найдена в проекте")
		}
		if str(v, "agent_version_id") != agent {
			return invalidAt("/run_ids", "BUILD_MISMATCH", "Проверка относится к другой сборке")
		}
		if str(v, "status") != "completed" || str(v, "verdict") != "pass" {
			return invalidAt("/run_ids", "RUN_NOT_PASSED", "Нужны завершённые успешные проверки")
		}
	}
	return nil
}

func readyBuild(ctx context.Context, q Queryer, project, id string) (Object, error) {
	v, e := record(ctx, q, buildRecord, project, id)
	if e != nil {
		return nil, invalidAt("/build_id", "UNKNOWN_BUILD", "Сборка не найдена в проекте")
	}
	if str(v, "state") != "ready" {
		return nil, fail(409, "BUILD_NOT_READY", "Сборка ещё не готова")
	}
	return v, nil
}

func saleHistory(ctx context.Context, tx pgx.Tx, project, id string, revision int, action string, detail Object) error {
	if _, e := tx.Exec(ctx, "INSERT INTO sale_history(sale_id,revision,action,actor,detail) VALUES($1,$2,$3,$4,$5)", id, revision, action, actor(ctx).ID, encode(detail)); e != nil {
		return e
	}
	return audit(ctx, tx, project, actor(ctx).ID, "sale."+action, id)
}

func (a *App) offer(w http.ResponseWriter, r *http.Request) (any, error) {
	if e := a.operator(r); e != nil {
		return nil, e
	}
	o, e := input(w, r)
	if e != nil {
		return nil, e
	}
	return a.command(w, r, o, 201, func(tx pgx.Tx) (Object, error) {
		ctx, p := r.Context(), r.PathValue("project_id")
		if e := projectActive(ctx, tx, p); e != nil {
			return nil, e
		}
		build, e := readyBuild(ctx, tx, p, str(o, "build_id"))
		if e != nil {
			return nil, e
		}
		id, revision := revisionRef(o, "brief")
		brief, builtRevision := revisionRef(sub(build, "settings"), "brief")
		if id != brief || revision != builtRevision {
			return nil, invalidAt("/brief", "BUILD_MISMATCH", "Сборка сделана по другой редакции описания")
		}
		if e = checkSaleRuns(ctx, tx, p, str(build, "agent_version_id"), stringsOf(o["run_ids"])); e != nil {
			return nil, e
		}
		sale := ID()
		if _, e = tx.Exec(ctx, "INSERT INTO sales(id,project_id,offer,created_by) VALUES($1,$2,$3,$4)", sale, p, encode(o), actor(ctx).ID); e != nil {
			return nil, e
		}
		if e = saleHistory(ctx, tx, p, sale, 1, "offered", Object{}); e != nil {
			return nil, e
		}
		return loadSale(ctx, tx, p, sale)
	})
}

// saleCommand locks the order, checks its revision and records the transition.
func (a *App) saleCommand(w http.ResponseWriter, r *http.Request, action string, access func(context.Context, pgx.Tx, string) error, fn func(context.Context, pgx.Tx, string, Object, Object) (Object, error)) (any, error) {
	o, e := input(w, r)
	if e != nil {
		return nil, e
	}
	return a.command(w, r, o, 200, func(tx pgx.Tx) (Object, error) {
		ctx, p, id := r.Context(), r.PathValue("project_id"), r.PathValue("id")
		if e := access(ctx, tx, p); e != nil {
			return nil, e
		}
		v, e := loadSale(ctx, tx, p, id)
		if e != nil {
			return nil, e
		}
		if e = matchRevision(r, integer(v, "revision", 0)); e != nil {
			return nil, e
		}
		if str(v, "acceptance") == "terminated" {
			return nil, fail(409, "ORDER_TERMINATED", "Заказ закрыт")
		}
		detail, e := fn(ctx, tx, p, v, o)
		if e != nil {
			return nil, e
		}
		if _, e = tx.Exec(ctx, "UPDATE sales SET revision=revision+1 WHERE id=$1", id); e != nil {
			return nil, e
		}
		if e = saleHistory(ctx, tx, p, id, integer(v, "revision", 0)+1, action, detail); e != nil {
			return nil, e
		}
		return loadSale(ctx, tx, p, id)
	})
}

func ownerAccess(ctx context.Context, tx pgx.Tx, p string) error {
	return requireRole(ctx, tx, p, actor(ctx).ID, "owner")
}
func operatorAccess(ctx context.Context, tx pgx.Tx, p string) error {
	ok, e := isOperator(ctx, tx, p, actor(ctx).ID)
	if e == nil && !ok {
		e = fail(403, "FORBIDDEN", "Действие доступно только назначенному оператору")
	}
	return e
}

func (a *App) acceptSale(w http.ResponseWriter, r *http.Request) (any, error) {
	if e := a.commerceCommand(w, r); e != nil {
		return nil, e
	}
	return a.saleCommand(w, r, "accepted", ownerAccess, func(ctx context.Context, tx pgx.Tx, p string, v, o Object) (Object, error) {
		offer := sub(v, "offer")
		if str(v, "acceptance") != "proposed" {
			return nil, fail(409, "ORDER_STATE", "Принять можно только действующее предложение")
		}
		if str(o, "build_id") != str(offer, "build_id") {
			return nil, invalidAt("/build_id", "BUILD_MISMATCH", "Предложение относится к другой сборке")
		}
		shown, seen := stringsOf(offer["run_ids"]), stringsOf(o["run_ids"])
		slices.Sort(shown)
		slices.Sort(seen)
		if !slices.Equal(shown, seen) {
			return nil, invalidAt("/run_ids", "REPORTS_MISMATCH", "Подтвердите все проверки из предложения")
		}
		build, e := readyBuild(ctx, tx, p, str(o, "build_id"))
		if e != nil {
			return nil, e
		}
		if e = checkSaleRuns(ctx, tx, p, str(build, "agent_version_id"), seen); e != nil {
			return nil, e
		}
		_, e = tx.Exec(ctx, "UPDATE sales SET acceptance='accepted',accepted_build_sha256=$2,accepted_by=$3,accepted_at=now() WHERE id=$1", v["id"], build["build_sha256"], actor(ctx).ID)
		return Object{"build_id": o["build_id"], "build_sha256": build["build_sha256"], "run_ids": o["run_ids"]}, e
	})
}

func (a *App) requestChanges(w http.ResponseWriter, r *http.Request) (any, error) {
	if e := a.commerceCommand(w, r); e != nil {
		return nil, e
	}
	return a.saleCommand(w, r, "changes_requested", ownerAccess, func(ctx context.Context, tx pgx.Tx, p string, v, o Object) (Object, error) {
		if str(v, "acceptance") != "proposed" {
			return nil, fail(409, "ORDER_STATE", "Изменения можно запросить только для действующего предложения")
		}
		_, e := tx.Exec(ctx, "UPDATE sales SET acceptance='changes_requested',reason=$2 WHERE id=$1", v["id"], o["reason"])
		return o, e
	})
}

// recordPayment stores a fact confirmed outside the platform. It never moves money.
func (a *App) recordPayment(w http.ResponseWriter, r *http.Request) (any, error) {
	if e := a.operator(r); e != nil {
		return nil, e
	}
	return a.saleCommand(w, r, "payment", operatorAccess, func(ctx context.Context, tx pgx.Tx, p string, v, o Object) (Object, error) {
		if str(o, "status") == "paid" {
			if str(v, "payment") != "pending" {
				return nil, fail(409, "ORDER_STATE", "Оплата уже отмечена")
			}
			_, e := tx.Exec(ctx, "UPDATE sales SET payment='paid' WHERE id=$1", v["id"])
			return o, e
		}
		if str(v, "payment") != "paid" {
			return nil, fail(409, "ORDER_STATE", "Возврат возможен только после оплаты")
		}
		if _, e := tx.Exec(ctx, "UPDATE sales SET payment='refunded',acceptance='terminated' WHERE id=$1", v["id"]); e != nil {
			return nil, e
		}
		live, e := records(ctx, tx, "SELECT jsonb_build_object('id',id) FROM deployments WHERE order_id=$1 AND state IN('provisioning','active')", v["id"])
		if e != nil {
			return nil, e
		}
		for _, d := range live {
			if e = revokeAccess(ctx, tx, p, str(d, "id")); e != nil {
				return nil, e
			}
		}
		return o, nil
	})
}

const deploymentRecord = "SELECT jsonb_strip_nulls(jsonb_build_object('id',d.id,'order_id',d.order_id,'build_id',d.build_id,'state',d.state,'endpoint',d.endpoint,'package_sha256',d.package_sha256,'error',d.error)) FROM deployments d WHERE d.project_id=$1"

// deploymentView replaces the internal address with the public gateway, because client
// keys, quotas and revocation work only there.
func (a *App) deploymentView(v Object) Object {
	if v["endpoint"] != nil && a.Config.GatewayURL != "" {
		v["endpoint"] = a.Config.GatewayURL
	}
	return v
}

func (a *App) loadDeployment(ctx context.Context, q Queryer, project, id string) (Object, error) {
	if !validID(id) {
		return nil, notFound()
	}
	v, e := record(ctx, q, deploymentRecord+" AND d.id=$2", project, id)
	if e != nil {
		return nil, e
	}
	return a.deploymentView(v), nil
}

func (a *App) listDeployments(w http.ResponseWriter, r *http.Request) (any, error) {
	if e := a.authorize(r, "owner"); e != nil {
		return nil, e
	}
	items, e := records(r.Context(), a.DB.Pool, deploymentRecord+" ORDER BY d.created_at DESC,d.id LIMIT 1000", r.PathValue("project_id"))
	for i := range items {
		items[i] = a.deploymentView(items[i])
	}
	return Object{"items": items}, e
}

func (a *App) getDeployment(w http.ResponseWriter, r *http.Request) (any, error) {
	if e := a.authorize(r, "owner"); e != nil {
		return nil, e
	}
	return a.loadDeployment(r.Context(), a.DB.Pool, r.PathValue("project_id"), r.PathValue("id"))
}

func (a *App) deploy(w http.ResponseWriter, r *http.Request) (any, error) {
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
	return a.command(w, r, o, 202, func(tx pgx.Tx) (Object, error) {
		ctx, p := r.Context(), r.PathValue("project_id")
		if e := ownerAccess(ctx, tx, p); e != nil {
			return nil, e
		}
		v, e := loadSale(ctx, tx, p, str(o, "order_id"))
		if e != nil {
			return nil, e
		}
		if str(v, "acceptance") != "accepted" || str(v, "payment") != "paid" {
			return nil, &APIError{409, "ORDER_NOT_READY", "Размещение доступно после приёмки и оплаты", Object{"acceptance": v["acceptance"], "payment": v["payment"]}}
		}
		var live bool
		var accepted string
		if e = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM deployments WHERE order_id=$1 AND state IN('provisioning','active')),accepted_build_sha256 FROM sales WHERE id=$1", v["id"]).Scan(&live, &accepted); e != nil {
			return nil, e
		}
		if live {
			return nil, fail(409, "DEPLOYMENT_EXISTS", "У заказа уже есть действующее размещение")
		}
		offer := sub(v, "offer")
		build, e := readyBuild(ctx, tx, p, str(offer, "build_id"))
		if e != nil {
			return nil, e
		}
		if str(build, "build_sha256") != accepted {
			return nil, fail(409, "BUILD_MISMATCH", "Сборка отличается от принятой")
		}
		id := ID()
		request := Object{"build_sha256": accepted, "hosting": offer["hosting"], "monthly_limit": offer["monthly_limit"]}
		if _, e = tx.Exec(ctx, "INSERT INTO deployments(id,project_id,order_id,build_id,build_sha256,hosting,monthly_limit) VALUES($1,$2,$3,$4,$5,$6,$7)", id, p, v["id"], offer["build_id"], accepted, offer["hosting"], integer(offer, "monthly_limit", 0)); e != nil {
			return nil, e
		}
		if _, e = a.enqueueTask(ctx, tx, taskSpec{project: p, service: "delivery", operation: "Provision", object: id, input: request, deadlineSeconds: 900}); e != nil {
			return nil, e
		}
		return a.loadDeployment(ctx, tx, p, id)
	})
}

// revokeAccess closes our side at once and asks the provider to stop the instance. It
// works for archived projects too.
func revokeAccess(ctx context.Context, tx pgx.Tx, project, id string) error {
	tag, e := tx.Exec(ctx, "UPDATE deployments SET state='revoked',revoked_at=now() WHERE id=$1 AND state<>'revoked'", id)
	if e != nil || tag.RowsAffected() == 0 {
		return e
	}
	if _, e = tx.Exec(ctx, "UPDATE deployment_keys SET revoked_at=now() WHERE deployment_id=$1 AND revoked_at IS NULL", id); e != nil {
		return e
	}
	if _, e = tx.Exec(ctx, "UPDATE tasks SET state='cancelled',lease_expiry=NULL,finished_at=now() WHERE object_id=$1 AND operation='Provision' AND state IN('queued','running')", id); e != nil {
		return e
	}
	b, h, e := canonical(Object{})
	if e != nil {
		return e
	}
	if _, e = tx.Exec(ctx, "INSERT INTO tasks(id,project_id,service,operation,object_id,actor,input,input_sha256,context,deadline_seconds,trace_id) VALUES($1,$2,'delivery','Revoke',$3,$4,$5,$6,'{}',300,'')", ID(), project, id, actor(ctx).ID, b, h); e != nil {
		return e
	}
	return audit(ctx, tx, project, actor(ctx).ID, "deployment.revoked", id)
}

func (a *App) revokeDeployment(w http.ResponseWriter, r *http.Request) (any, error) {
	// Revocation stays available when the commerce feature is switched off.
	if e := a.authorize(r, "owner"); e != nil {
		return nil, e
	}
	if e := noBody(w, r); e != nil {
		return nil, e
	}
	return a.command(w, r, Object{}, 200, func(tx pgx.Tx) (Object, error) {
		ctx, p, id := r.Context(), r.PathValue("project_id"), r.PathValue("id")
		if e := ownerAccess(ctx, tx, p); e != nil {
			return nil, e
		}
		if _, e := a.loadDeployment(ctx, tx, p, id); e != nil {
			return nil, e
		}
		if e := revokeAccess(ctx, tx, p, id); e != nil {
			return nil, e
		}
		return a.loadDeployment(ctx, tx, p, id)
	})
}

// rotateKey shows the secret once. The previous key stops working in the same transaction.
func (a *App) rotateKey(w http.ResponseWriter, r *http.Request) (any, error) {
	if e := a.commerceCommand(w, r); e != nil {
		return nil, e
	}
	if e := noBody(w, r); e != nil {
		return nil, e
	}
	ctx, p, id := r.Context(), r.PathValue("project_id"), r.PathValue("id")
	var enabled bool
	if e := a.DB.Pool.QueryRow(ctx, "SELECT totp_enabled_at IS NOT NULL FROM users WHERE id=$1", actor(ctx).ID).Scan(&enabled); e != nil {
		return nil, e
	}
	if !enabled {
		return nil, fail(403, "MFA_REQUIRED", "Включите второй фактор, чтобы выпускать ключи клиента")
	}
	if e := a.recentFactor(ctx); e != nil {
		return nil, e
	}
	key, secret := ID(), "plg_"+token()
	e := a.DB.Tx(ctx, func(tx pgx.Tx) error {
		if e := ownerAccess(ctx, tx, p); e != nil {
			return e
		}
		if _, e := a.loadDeployment(ctx, tx, p, id); e != nil {
			return e
		}
		var state, hosting string
		if e := tx.QueryRow(ctx, "SELECT state,hosting FROM deployments WHERE id=$1 FOR UPDATE", id).Scan(&state, &hosting); e != nil {
			return e
		}
		if state != "active" || hosting != "cloud" {
			return fail(409, "DEPLOYMENT_STATE", "Ключ выпускается только для действующего облачного размещения")
		}
		if _, e := tx.Exec(ctx, "UPDATE deployment_keys SET revoked_at=now() WHERE deployment_id=$1 AND revoked_at IS NULL", id); e != nil {
			return e
		}
		if _, e := tx.Exec(ctx, "INSERT INTO deployment_keys(id,deployment_id,key_hash,created_by) VALUES($1,$2,$3,$4)", key, id, hash([]byte(secret)), actor(ctx).ID); e != nil {
			return e
		}
		return audit(ctx, tx, p, actor(ctx).ID, "deployment.key_issued", key)
	})
	if e != nil {
		return nil, e
	}
	writeJSON(w, 201, Object{"key_id": key, "secret": secret})
	return nil, nil
}

func (a *App) usage(w http.ResponseWriter, r *http.Request) (any, error) {
	if e := a.authorize(r, "owner"); e != nil {
		return nil, e
	}
	v, e := record(r.Context(), a.DB.Pool, `WITH period AS (SELECT date_trunc('month',now() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC' s,(date_trunc('month',now() AT TIME ZONE 'UTC')+interval '1 month') AT TIME ZONE 'UTC' e)
		SELECT jsonb_build_object('period_start',p.s,'period_end',p.e,'currency','RUB','limit',(SELECT sum(monthly_limit) FROM deployments WHERE project_id=$1 AND hosting='cloud' AND (state='active' OR revoked_at>=p.s)),
		'messages',(SELECT count(*) FROM deployment_messages m JOIN deployments d ON d.id=m.deployment_id WHERE d.project_id=$1 AND m.created_at>=p.s),
		'spent_minor',(SELECT coalesce(sum(m.spent_minor),0) FROM deployment_messages m JOIN deployments d ON d.id=m.deployment_id WHERE d.project_id=$1 AND m.created_at>=p.s)) FROM period p`, r.PathValue("project_id"))
	if e != nil {
		return nil, e
	}
	if v["limit"] == nil {
		return nil, fail(404, "NO_DEPLOYMENT", "В этом месяце нет облачного размещения")
	}
	return v, nil
}

// AssignOperator is the administrative command behind "platform operator".
func (a *App) AssignOperator(ctx context.Context, action, user, project string) error {
	if !validID(user) || !validID(project) || (action != "grant" && action != "revoke") {
		return errors.New("usage: operator grant|revoke USER_UUID PROJECT_UUID")
	}
	return a.DB.Tx(ctx, func(tx pgx.Tx) error {
		if action == "revoke" {
			if _, e := tx.Exec(ctx, "DELETE FROM operator_assignments WHERE user_id=$1 AND project_id=$2", user, project); e != nil {
				return e
			}
			return audit(ctx, tx, project, "operator", "operator.revoked", user)
		}
		role, e := memberRole(ctx, tx, project, user)
		if e != nil {
			return e
		}
		if role != "" {
			return errors.New("a project member cannot be its operator")
		}
		if _, e = tx.Exec(ctx, "INSERT INTO operator_assignments(user_id,project_id) VALUES($1,$2) ON CONFLICT DO NOTHING", user, project); e != nil {
			return e
		}
		return audit(ctx, tx, project, "operator", "operator.granted", user)
	})
}

func (a *App) updateProject(ctx context.Context, project, column, action string, value any) error {
	if !validID(project) {
		return errors.New("project must be a UUID")
	}
	return a.DB.Tx(ctx, func(tx pgx.Tx) error {
		tag, e := tx.Exec(ctx, "UPDATE projects SET "+column+"=$2 WHERE id=$1", project, value)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			return notFound()
		}
		return audit(ctx, tx, project, "operator", action, project)
	})
}

func (a *App) SetExternalModel(ctx context.Context, project, state string) error {
	if state != "on" && state != "off" {
		return errors.New("usage: external-model PROJECT_UUID on|off")
	}
	return a.updateProject(ctx, project, "external_model_allowed", "project.external_model_"+state, state == "on")
}

func (a *App) SetTesterBudget(ctx context.Context, project string, minor int64) error {
	if minor < 0 {
		return errors.New("budget must not be negative")
	}
	return a.updateProject(ctx, project, "tester_monthly_budget_minor", "project.tester_budget", minor)
}
