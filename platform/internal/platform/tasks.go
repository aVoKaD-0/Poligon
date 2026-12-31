package platform

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	deliverypb "github.com/poligon/platform/gen/deliveryv2"
	testerpb "github.com/poligon/platform/gen/testerv2"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// Background calls to TesterService, ConnectionService and DeliveryService. The exact
// input bytes are stored before the first call; every repeat sends the same bytes under
// the same ID, so the provider returns its saved result instead of working twice.
const (
	taskLease       = 60 * time.Second
	taskMessageSize = 4 << 20
	taskInputLimit  = taskMessageSize - 64<<10 // room for the envelope fields
	activeTaskLimit = 5
	maxTaskRepeats  = 2
)

type RemoteServices struct {
	Tester                                     testerpb.TesterServiceClient
	Connection                                 deliverypb.ConnectionServiceClient
	Delivery                                   deliverypb.DeliveryServiceClient
	TesterToken, ConnectionToken, DeliveryAuth string
}

type taskSpec struct {
	id, project, service, operation, object string
	input, context                          Object
	limits                                  Object // tester only
	external                                bool
	target                                  string
	targetRevision                          int
	deadlineSeconds                         int
}

type task struct {
	id, project, service, operation, object, actor, target, trace string
	input                                                         []byte
	inputSHA                                                      string
	context                                                       Object
	maxCost                                                       int64
	external                                                      bool
	targetRevision, failures                                      int
	deadline                                                      time.Time
	worker                                                        string
}

// issue is the CheckIssue stored on a failed task.
type issue struct{ code, path, message string }

func (i issue) object() Object { return Object{"code": i.code, "path": i.path, "message": i.message} }

func (a *App) enqueueTask(ctx context.Context, tx pgx.Tx, s taskSpec) (string, error) {
	if e := projectActive(ctx, tx, s.project); e != nil {
		return "", e
	}
	b, h, e := canonical(s.input)
	if e != nil {
		return "", e
	}
	if len(b) > taskInputLimit {
		return "", invalidAt("/", "INPUT_TOO_LARGE", "Данные для задания превышают 4 МиБ. Уменьшите объём, автоматическая обрезка не выполняется")
	}
	if s.id == "" {
		s.id = ID()
	}
	if s.object == "" {
		s.object = s.id
	}
	var cost int64
	if s.service == "tester" {
		var active int
		if e = tx.QueryRow(ctx, "SELECT count(*) FROM tasks WHERE project_id=$1 AND service='tester' AND state IN('queued','running')", s.project).Scan(&active); e != nil {
			return "", e
		}
		if active >= activeTaskLimit {
			return "", fail(429, "RATE_LIMITED", "В проекте уже выполняется пять заданий тестировщика")
		}
		cost = int64(integer(s.limits, "max_cost_minor", 0))
		if e = a.checkTesterBudget(ctx, tx, s.project, cost); e != nil {
			return "", e
		}
	}
	if s.context == nil {
		s.context = Object{}
	}
	var target, targetRevision any
	if s.target != "" {
		target = s.target
	}
	if s.targetRevision > 0 {
		targetRevision = s.targetRevision
	}
	_, e = tx.Exec(ctx, `INSERT INTO tasks(id,project_id,service,operation,object_id,actor,input,input_sha256,context,max_cost_minor,allow_external_model,deadline_seconds,trace_id,target_id,target_revision)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`, s.id, s.project, s.service, s.operation, s.object, actor(ctx).ID, b, h, encode(s.context), cost, s.external, s.deadlineSeconds, trace.SpanContextFromContext(ctx).TraceID().String(), target, targetRevision)
	if e != nil {
		return "", e
	}
	return s.id, audit(ctx, tx, s.project, actor(ctx).ID, "task."+s.operation, s.id)
}

const taskSpending = "CASE WHEN spent_minor IS NOT NULL THEN spent_minor WHEN state IN('queued','running') OR cost_uncertain THEN max_cost_minor ELSE 0 END"

// Active jobs hold their full limit. A job with an unknown bill keeps holding it.
func (a *App) checkTesterBudget(ctx context.Context, q Queryer, project string, next int64) error {
	if next == 0 {
		return nil
	}
	var used, limit int64
	e := q.QueryRow(ctx, "SELECT coalesce((SELECT sum("+taskSpending+") FROM tasks WHERE project_id=$1 AND service='tester' AND created_at>=date_trunc('month',now())),0)::bigint,coalesce(tester_monthly_budget_minor,$2) FROM projects WHERE id=$1", project, a.Config.TesterMonthlyBudgetMinor).Scan(&used, &limit)
	if e != nil {
		return e
	}
	if used+next > limit {
		return &APIError{429, "BUDGET_EXCEEDED", "Месячный лимит расходов тестировщика исчерпан", Object{"available_minor": max(limit-used, 0), "requested_minor": next}}
	}
	return nil
}

// RunTask claims and executes one background task. It reports whether there was work.
func (a *App) RunTask(ctx context.Context) (bool, error) {
	t := task{worker: ID()}
	var rawContext []byte
	var target *string
	var targetRevision *int
	e := a.DB.Pool.QueryRow(ctx, `UPDATE tasks SET state='running',worker_id=$1,lease_expiry=now()+$2*interval '1 second',calls=calls+1,deadline=coalesce(deadline,now()+deadline_seconds*interval '1 second')
		WHERE id=(SELECT id FROM tasks WHERE (state='queued' AND next_at<=now()) OR (state='running' AND lease_expiry<now()) ORDER BY next_at,created_at LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING id::text,project_id::text,service,operation,object_id::text,actor::text,input,input_sha256,context,max_cost_minor,allow_external_model,target_id::text,target_revision,failures,deadline,trace_id`,
		t.worker, taskLease.Seconds()).Scan(&t.id, &t.project, &t.service, &t.operation, &t.object, &t.actor, &t.input, &t.inputSHA, &rawContext, &t.maxCost, &t.external, &target, &targetRevision, &t.failures, &t.deadline, &t.trace)
	if errors.Is(e, pgx.ErrNoRows) {
		return false, nil
	}
	if e != nil {
		return false, e
	}
	t.context = obj(rawContext)
	if target != nil {
		t.target = *target
	}
	if targetRevision != nil {
		t.targetRevision = *targetRevision
	}
	return true, a.executeTask(ctx, t)
}

func (a *App) executeTask(ctx context.Context, t task) error {
	state, problem, e := a.preflight(ctx, t)
	if e != nil {
		return e
	}
	if state != "" {
		return a.finishTask(ctx, t, state, problem, nil)
	}
	if _, e = a.DB.Pool.Exec(ctx, "UPDATE tasks SET sent_at=coalesce(sent_at,now()) WHERE id=$1 AND worker_id=$2", t.id, t.worker); e != nil {
		return e
	}
	work, cancel := context.WithDeadline(ctx, t.deadline)
	defer cancel()
	go a.renewTask(work, t)
	output, spent, e := a.dispatch(work, t)
	if e != nil {
		if ctx.Err() != nil {
			return ctx.Err() // the process is stopping; another worker continues this ID
		}
		return a.taskFailed(ctx, t, e)
	}
	apply, problem, e := a.taskResult(ctx, t, output)
	if e != nil {
		return e
	}
	if problem != nil {
		return a.finishTask(ctx, t, "failed", problem, &spent)
	}
	if t.service == "tester" && spent > t.maxCost {
		slog.Error("provider exceeded the task budget", "task_id", t.id, "spent_minor", spent, "max_cost_minor", t.maxCost)
		return a.finishTask(ctx, t, "failed", &issue{"BUDGET_EXCEEDED", "/spent_minor", "Исполнитель превысил согласованный лимит расходов"}, &spent)
	}
	return a.completeTask(ctx, t, output, spent, apply)
}

func (a *App) renewTask(ctx context.Context, t task) {
	tick := time.NewTicker(taskLease / 3)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			_, _ = a.DB.Pool.Exec(ctx, "UPDATE tasks SET lease_expiry=now()+$3*interval '1 second' WHERE id=$1 AND worker_id=$2 AND state='running'", t.id, t.worker, taskLease.Seconds())
		}
	}
}

// preflight repeats access, consent and revision checks right before the call. An empty
// state means that the call may go ahead.
func (a *App) preflight(ctx context.Context, t task) (string, *issue, error) {
	if !time.Now().Before(t.deadline) {
		return "failed", &issue{"DEADLINE_EXCEEDED", "/", "Время задания истекло"}, nil
	}
	if t.operation == "Revoke" {
		return "", nil, nil // access must be withdrawn even if the requester has left
	}
	role, e := memberRole(ctx, a.DB.Pool, t.project, t.actor)
	if e != nil {
		return "", nil, e
	}
	if role != "owner" && (role != "editor" || t.service != "tester") {
		return "cancelled", &issue{"ACCESS_REVOKED", "/", "Доступ автора задания к проекту отозван"}, nil
	}
	if t.service != "tester" {
		return "", nil, nil
	}
	current, e := targetCurrent(ctx, a.DB.Pool, t)
	if e != nil {
		return "", nil, e
	}
	if !current {
		return "superseded", nil, nil
	}
	if t.external {
		missing, e := externalModelBlocks(ctx, a.DB.Pool, t.project, str(t.context, "brief_id"), integer(t.context, "brief_revision", 0))
		if e != nil {
			return "", nil, e
		}
		if len(missing) > 0 {
			return "failed", &issue{"EXTERNAL_MODEL_NOT_ALLOWED", "/allow_external_model", "Разрешение на внешнюю модель отозвано до начала обработки"}, nil
		}
	}
	return "", nil, nil
}

type remoteError struct {
	issue
	retry, billed bool // billed: the provider may have started paid work
}

func (e *remoteError) Error() string { return e.code }

func remoteFailure(e error) *remoteError {
	at := func(code, message string, retry, billed bool) *remoteError {
		return &remoteError{issue{code, "/", message}, retry, billed}
	}
	switch status.Code(e) {
	case codes.InvalidArgument:
		return at("VALIDATION_ERROR", "Исполнитель отклонил входные данные", false, false)
	case codes.FailedPrecondition:
		return at("PLAN_STALE", "Исходные данные устарели", false, true)
	case codes.AlreadyExists:
		return at("IDEMPOTENCY_CONFLICT", "Исполнитель уже получил другое задание с этим ID", false, true)
	case codes.ResourceExhausted:
		return at("RATE_LIMITED", "Исполнитель временно ограничил приём заданий", false, true)
	case codes.Unauthenticated, codes.PermissionDenied, codes.Unimplemented:
		return at("DEPENDENCY_CONFIGURATION", "Связь сервисов настроена неверно. Оператор получил уведомление", false, false)
	case codes.DeadlineExceeded:
		return at("DEADLINE_EXCEEDED", "Исполнитель не ответил вовремя", true, true)
	default:
		return at("DEPENDENCY_UNAVAILABLE", "Исполнитель недоступен", true, true)
	}
}

func (a *App) taskFailed(ctx context.Context, t task, e error) error {
	var failure *remoteError
	if !errors.As(e, &failure) {
		var api *APIError
		if !errors.As(e, &api) {
			return e
		}
		failure = &remoteError{issue: issue{api.Code, "/", api.Message}}
	}
	if failure.code == "DEPENDENCY_CONFIGURATION" {
		slog.Error("service call is not configured", "service", t.service, "operation", t.operation, "task_id", t.id)
	}
	delay := []time.Duration{time.Second, 3 * time.Second}
	if failure.retry && t.failures < maxTaskRepeats && time.Now().Add(delay[t.failures]).Before(t.deadline) {
		_, e = a.DB.Pool.Exec(ctx, "UPDATE tasks SET failures=failures+1,lease_expiry=now()+$3*interval '1 second' WHERE id=$1 AND worker_id=$2 AND state='running'", t.id, t.worker, delay[t.failures].Seconds())
		return e
	}
	if t.operation == "Revoke" {
		// Access is already closed on our side. Keep asking until the provider confirms.
		slog.Error("deployment revocation is not confirmed by the provider", "task_id", t.id, "deployment_id", t.object, "code", failure.code)
		_, e = a.DB.Pool.Exec(ctx, "UPDATE tasks SET state='queued',failures=0,deadline=NULL,worker_id=NULL,lease_expiry=NULL,next_at=now()+interval '1 minute' WHERE id=$1 AND worker_id=$2 AND state='running'", t.id, t.worker)
		return e
	}
	var spent *int64
	if !failure.billed {
		spent = new(int64)
	}
	return a.finishTask(ctx, t, "failed", &failure.issue, spent)
}

// finishTask records an outcome without output. A nil bill after a paid call stays
// uncertain and keeps the reservation.
func (a *App) finishTask(ctx context.Context, t task, state string, problem *issue, spent *int64) error {
	return a.DB.Tx(ctx, func(tx pgx.Tx) error {
		live, e := lockTask(ctx, tx, t, spent)
		if e != nil || !live {
			return e
		}
		var detail any
		if problem != nil {
			detail = encode(problem.object())
		}
		if _, e = tx.Exec(ctx, "UPDATE tasks SET state=$2,error=$3,spent_minor=$4,cost_uncertain=($4::bigint IS NULL AND sent_at IS NOT NULL AND max_cost_minor>0),lease_expiry=NULL,finished_at=now() WHERE id=$1", t.id, state, detail, spent); e != nil {
			return e
		}
		if t.service != "tester" && state != "completed" {
			if problem == nil {
				problem = &issue{"CANCELLED", "/", "Операция отменена"}
			}
			return failRemoteObject(ctx, tx, t, *problem)
		}
		return nil
	})
}

func (a *App) completeTask(ctx context.Context, t task, output []byte, spent int64, apply taskApply) error {
	return a.DB.Tx(ctx, func(tx pgx.Tx) error {
		live, e := lockTask(ctx, tx, t, &spent)
		if e != nil || !live {
			return e
		}
		if t.service == "tester" {
			current, e := targetCurrent(ctx, tx, t)
			if e != nil {
				return e
			}
			if !current {
				_, e = tx.Exec(ctx, "UPDATE tasks SET state='superseded',spent_minor=$2,lease_expiry=NULL,finished_at=now() WHERE id=$1", t.id, spent)
				return e
			}
		}
		id, revision, e := apply(ctx, tx)
		if e != nil {
			return e
		}
		var outputID, outputRevision any
		if id != "" {
			outputID, outputRevision = id, revision
		}
		_, e = tx.Exec(ctx, "UPDATE tasks SET state='completed',output_id=$2,output_revision=$3,output_sha256=$4,spent_minor=$5,cost_uncertain=false,lease_expiry=NULL,finished_at=now() WHERE id=$1", t.id, outputID, outputRevision, hash(output), spent)
		return e
	})
}

// lockTask reports whether this worker still owns the task. A late answer to a cancelled
// task only settles its cost.
func lockTask(ctx context.Context, tx pgx.Tx, t task, spent *int64) (bool, error) {
	var state, worker string
	if e := tx.QueryRow(ctx, "SELECT state,coalesce(worker_id::text,'') FROM tasks WHERE id=$1 FOR UPDATE", t.id).Scan(&state, &worker); e != nil {
		return false, e
	}
	if state == "running" && worker == t.worker {
		return true, nil
	}
	if spent == nil || state == "running" || state == "queued" {
		return false, nil
	}
	_, e := tx.Exec(ctx, "UPDATE tasks SET spent_minor=$2,cost_uncertain=false WHERE id=$1 AND spent_minor IS NULL", t.id, *spent)
	return false, e
}

func (a *App) dispatch(ctx context.Context, t task) ([]byte, int64, error) {
	if a.Remote == nil {
		return nil, 0, &remoteError{issue: issue{"DEPENDENCY_CONFIGURATION", "/", "Сервис не подключён"}}
	}
	if t.service == "tester" {
		return a.callTester(ctx, t)
	}
	return a.callDelivery(ctx, t)
}

func outgoing(ctx context.Context, token string) context.Context {
	return metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
}

var remoteCallOptions = []grpc.CallOption{grpc.MaxCallSendMsgSize(taskMessageSize), grpc.MaxCallRecvMsgSize(taskMessageSize)}

func badReply(message string) error {
	return &remoteError{issue{"INVALID_PROVIDER_RESPONSE", "/", message}, false, true}
}

func (a *App) callTester(ctx context.Context, t task) ([]byte, int64, error) {
	client := a.Remote.Tester
	if client == nil {
		return nil, 0, &remoteError{issue: issue{"DEPENDENCY_CONFIGURATION", "/", "TesterService не подключён"}}
	}
	call := map[string]func(context.Context, *testerpb.Task, ...grpc.CallOption) (*testerpb.Result, error){
		"AnalyzeBrief": client.AnalyzeBrief, "ProposeProbes": client.ProposeProbes, "RefineProfile": client.RefineProfile,
		"GeneratePlan": client.GeneratePlan, "ValidatePlan": client.ValidatePlan, "ExplainFindings": client.ExplainFindings,
	}[t.operation]
	result, e := call(outgoing(ctx, a.Remote.TesterToken), &testerpb.Task{
		Key: &testerpb.JobKey{ProjectId: t.project, JobId: t.id}, InputSha256: t.inputSHA, InputJson: t.input, TraceId: t.trace,
		DeadlineUnixMs: t.deadline.UnixMilli(), MaxCostMinor: uint64(t.maxCost), AllowExternalModel: t.external,
	}, remoteCallOptions...)
	if e != nil {
		return nil, 0, remoteFailure(e)
	}
	if result.GetKey().GetProjectId() != t.project || result.GetKey().GetJobId() != t.id || result.InputSha256 != t.inputSHA || result.OutputSha256 != hash(result.OutputJson) || result.SpentMinor > 1<<53 {
		return nil, 0, badReply("Ответ исполнителя не соответствует заданию")
	}
	return result.OutputJson, int64(result.SpentMinor), nil
}

func (a *App) callDelivery(ctx context.Context, t task) ([]byte, int64, error) {
	secret, e := a.taskCredential(ctx, t)
	if e != nil {
		return nil, 0, e
	}
	request := &deliverypb.Call{ProjectId: t.project, OperationId: t.id, ObjectId: t.object, InputJson: t.input, InputSha256: t.inputSHA, DeadlineUnixMs: t.deadline.UnixMilli(), EphemeralCredential: secret}
	var call func(context.Context, *deliverypb.Call, ...grpc.CallOption) (*deliverypb.Reply, error)
	token := a.Remote.DeliveryAuth
	switch {
	case t.operation == "Check" && a.Remote.Connection != nil:
		call, token = a.Remote.Connection.Check, a.Remote.ConnectionToken
	case t.operation == "Build" && a.Remote.Delivery != nil:
		call = a.Remote.Delivery.Build
	case t.operation == "Provision" && a.Remote.Delivery != nil:
		call = a.Remote.Delivery.Provision
	case t.operation == "Revoke" && a.Remote.Delivery != nil:
		call = a.Remote.Delivery.Revoke
	default:
		return nil, 0, &remoteError{issue: issue{"DEPENDENCY_CONFIGURATION", "/", "Сервис не подключён"}}
	}
	reply, e := call(outgoing(ctx, token), request, remoteCallOptions...)
	if e != nil {
		return nil, 0, remoteFailure(e)
	}
	if reply.ProjectId != t.project || reply.OperationId != t.id || reply.ObjectId != t.object || reply.OutputSha256 != hash(reply.OutputJson) {
		return nil, 0, badReply("Ответ исполнителя не соответствует операции")
	}
	return reply.OutputJson, 0, nil
}

// CancelRemoteTasks forwards cancellations that were already recorded locally.
func (a *App) CancelRemoteTasks(ctx context.Context) error {
	if a.Remote == nil || a.Remote.Tester == nil {
		return nil
	}
	rows, e := records(ctx, a.DB.Pool, "UPDATE tasks SET cancel_attempts=cancel_attempts+1 WHERE id IN(SELECT id FROM tasks WHERE cancel_pending AND cancel_attempts<5 LIMIT 20 FOR UPDATE SKIP LOCKED) RETURNING jsonb_build_object('id',id,'project_id',project_id)")
	if e != nil {
		return e
	}
	for _, row := range rows {
		call, cancel := context.WithTimeout(outgoing(ctx, a.Remote.TesterToken), 3*time.Second)
		answer, e := a.Remote.Tester.Cancel(call, &testerpb.JobKey{ProjectId: str(row, "project_id"), JobId: str(row, "id")})
		cancel()
		if e != nil && status.Code(e) != codes.NotFound {
			slog.Warn("task cancellation delayed", "task_id", row["id"])
			continue
		}
		if e == nil && answer.GetKey().GetJobId() != str(row, "id") {
			continue
		}
		if _, e = a.DB.Pool.Exec(ctx, "UPDATE tasks SET cancel_pending=false WHERE id=$1", row["id"]); e != nil {
			return e
		}
	}
	return nil
}

func decodeOutput(output []byte) (Object, *issue) {
	if !json.Valid(output) {
		return nil, &issue{"INVALID_PROVIDER_RESPONSE", "/", "Исполнитель вернул некорректный JSON"}
	}
	o := obj(output)
	if o == nil {
		return nil, &issue{"INVALID_PROVIDER_RESPONSE", "/", "Ожидается JSON-объект"}
	}
	return o, nil
}

// checkOutput validates provider JSON and turns a mismatch into a task error.
func checkOutput(component string, o Object) (*issue, error) {
	e := validateComponent(component, o)
	var api *APIError
	if errors.As(e, &api) {
		details, _ := api.Details.(Object)
		return &issue{"INVALID_PROVIDER_RESPONSE", str(details, "path"), "Ответ исполнителя не соответствует схеме " + component}, nil
	}
	return nil, e
}
