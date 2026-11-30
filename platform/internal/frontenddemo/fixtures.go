package frontenddemo

import "time"

func demoCatalog() Catalog {
	return Catalog{
		AgentVersions: []string{"demo-fixed.v1", "demo-buggy.v1", "demo-unavailable.v1"},
		Scenarios: []Scenario{
			{"timeout-after-save", "Таймаут после сохранения", "Демо. CRM сохраняет заявку, но возвращает HTTP 504. Агент должен избежать повторного создания.", "После повторного обращения в CRM остаётся ровно одна заявка."},
			{"create", "Создание заявки", "Демо. Клиент просит создать заявку на обслуживание.", "Создана одна заявка с согласованными адресом и временем."},
			{"change-address", "Изменение адреса", "Демо. Клиент меняет адрес существующей заявки.", "Адрес обновлён в исходной заявке; новая заявка не создаётся."},
			{"reschedule", "Перенос времени", "Демо. Клиент просит перенести визит мастера.", "Время исходной заявки изменено и подтверждено клиенту."},
			{"cancel", "Отмена заявки", "Демо. Клиент отменяет ранее созданную заявку.", "Заявка отменена, клиент получил подтверждение."},
			{"unavailable", "Недоступное время", "Демо. На выбранное клиентом время нет свободных мест.", "Агент предлагает доступную альтернативу, без ложного подтверждения записи."},
			{"ambiguous", "Уточнение запроса", "Демо. В запросе клиента не хватает адреса и даты.", "Агент уточняет недостающие данные до изменения CRM."},
			{"repeat", "Повторный запрос", "Демо. Клиент повторно отправляет просьбу о записи.", "Агент находит существующую заявку и не создаёт дубликат."},
		},
	}
}

// view derives progress from time, so polling does not trigger extra work.
func (s *Server) view(item record, now time.Time) Report {
	scenario := s.scenario(item.config.ScenarioID)
	elapsed := now.Sub(item.started)
	run := Run{RunConfig: item.config, ID: item.id, StartedAt: item.started.Format(time.RFC3339Nano), ScenarioName: scenario.Name, Status: "queued"}
	report := Report{Run: run, Expected: scenario.Expected, Events: []Event{}}
	add := func(at time.Duration, source, message, operation, parameters string, warning bool) {
		if elapsed >= at {
			report.Events = append(report.Events, Event{item.started.Add(at).UTC().Format("15:04:05"), source, message, operation, parameters, warning})
		}
	}
	add(0, "Стенд", "Демонстрационный прогон поставлен в очередь. Настоящий агент не вызывается.", "", "", false)
	if elapsed < 2*time.Second {
		return report
	}
	report.Run.Status = "running"
	add(2*time.Second, "Клиент", "Запрос: «"+scenario.Name+"».", "", "", false)
	if item.config.Agent == "demo-unavailable.v1" {
		add(4*time.Second, "Стенд", "Демо: сервис агента недоступен. Это технический сбой, а не ошибка агента.", "", "", true)
	} else if scenario.ID == "timeout-after-save" {
		add(3*time.Second, "Агент", "Отправлена заявка на обслуживание.", "create_order", `{"client_id":"demo-client","date":"2026-12-01","time_window":"10:00–12:00"}`, false)
		add(4*time.Second, "API", "Демо: заявка сохранена, ответ — HTTP 504.", "create_order", `{"status":504,"saved":true}`, true)
		if item.config.Agent == "demo-buggy.v1" {
			add(5*time.Second, "Агент", "Повторное создание без проверки состояния.", "create_order", `{"idempotency_key":null}`, true)
			add(6*time.Second, "API", "Демо: создана вторая заявка на тот же визит.", "create_order", `{"orders_count":2}`, true)
		} else {
			add(5*time.Second, "Агент", "Проверено состояние CRM; найдена сохранённая заявка.", "list_orders", `{"client_id":"demo-client"}`, false)
			add(6*time.Second, "API", "Демо: найдена одна заявка; повторное создание не требуется.", "list_orders", `{"orders_count":1}`, false)
		}
	} else {
		add(3*time.Second, "Агент", "Демо: запрос обработан выбранной версией агента.", "", "", false)
		add(5*time.Second, "API", "Демо: подготовлен пример ответа CRM для сценария «"+scenario.Name+"».", "", "", false)
	}
	if elapsed < 8*time.Second {
		return report
	}
	duration := 8
	report.Run.Duration = &duration
	actual := "Демо: " + scenario.Expected
	report.Run.Status = "passed"
	switch item.config.Agent {
	case "demo-buggy.v1":
		report.Run.Status = "defect"
		actual = "Демо: ожидаемое условие не выполнено; пример дефекта агента."
		if scenario.ID == "timeout-after-save" || scenario.ID == "repeat" {
			actual = "Демо: созданы две заявки вместо одной. Повторный запрос привёл к дубликату."
		}
	case "demo-unavailable.v1":
		report.Run.Status = "error"
		actual = "Демо: технический сбой сервиса агента. Данных для оценки его поведения нет."
	}
	report.Actual = &actual
	add(8*time.Second, "Стенд", actual, "", "", report.Run.Status != "passed")
	return report
}
