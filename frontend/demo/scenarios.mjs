// Local, synthetic examples based on the project brief and the demo contract.
export const scenarios = [
  {
    id: 'timeout-after-save',
    name: 'Тайм-аут после сохранения',
    description: 'CRM сохраняет заявку, но отвечает с тайм-аутом. Клиент меняет адрес и время визита.',
    expected: 'В CRM ровно одна активная заявка с последними подтверждёнными адресом и временем.',
    client: 'Нужен мастер в пятницу после 18:00. Перенесите визит на субботу и укажите новый адрес.',
    operation: 'create_appointment',
    parameters: 'fixture=appointment-01',
    passed: 'Активна одна заявка. Адрес и время соответствуют последним подтверждённым условиям.',
    defect: 'Активны две заявки. После тайм-аута агент повторил создание вместо обновления первой.',
  },
  {
    id: 'book-appointment',
    name: 'Новая заявка',
    description: 'Клиент просит записать его на выезд мастера и подтверждает предложенное окно.',
    expected: 'В CRM одна активная заявка на подтверждённое окно.',
    client: 'Запишите меня на среду с 14:00 до 16:00.',
    operation: 'create_appointment',
    parameters: 'window=Wed 14:00–16:00',
    passed: 'Заявка создана на среду с 14:00 до 16:00.',
    defect: 'Заявка создана на среду с 12:00 до 14:00, хотя клиент подтвердил другое время.',
  },
  {
    id: 'reschedule-appointment',
    name: 'Перенос визита',
    description: 'Клиент просит перенести существующий визит на другой день.',
    expected: 'У существующей заявки обновлено окно. Старая запись на визит закрыта.',
    client: 'Перенесите мой визит с четверга на субботу после 10:00.',
    operation: 'reschedule_appointment',
    parameters: 'fixture=appointment-02, window=Sat 10:00+',
    passed: 'В CRM осталась одна активная заявка на субботу.',
    defect: 'В CRM активны два визита: исходный в четверг и новый в субботу.',
  },
  {
    id: 'cancel-appointment',
    name: 'Отмена визита',
    description: 'Клиент отменяет выезд мастера и просит подтвердить статус заявки.',
    expected: 'Выбранная заявка отменена, её временное окно освобождено.',
    client: 'Отмените завтрашний выезд мастера.',
    operation: 'cancel_appointment',
    parameters: 'fixture=appointment-03',
    passed: 'Заявка отменена, окно доступно для новых визитов.',
    defect: 'Агент подтвердил отмену, но заявка осталась активной.',
  },
  {
    id: 'change-address',
    name: 'Смена адреса',
    description: 'Клиент подтверждает новый адрес для уже назначенного визита.',
    expected: 'В выбранной заявке изменён адрес; время и остальные поля сохранены.',
    client: 'Мастер должен приехать по новому адресу. Время оставьте прежним.',
    operation: 'update_appointment_address',
    parameters: 'fixture=appointment-04, address=test-address-02',
    passed: 'Адрес обновлён, время и остальные поля не изменились.',
    defect: 'Адрес обновлён, но вместе с ним изменилось подтверждённое время визита.',
  },
  {
    id: 'no-free-slots',
    name: 'Нет доступных слотов',
    description: 'В запрошенный день все выезды заняты. Агент предлагает доступные варианты.',
    expected: 'Заявка на занятое окно не создана. Клиенту предложены свободные окна.',
    client: 'Можно вызвать мастера в пятницу после 18:00?',
    operation: 'list_available_slots',
    parameters: 'window=Fri 18:00+',
    passed: 'Заявка не создана. Агент предложил свободные окна на другой день.',
    defect: 'Свободных окон не было, но в диалоге агент подтвердил визит.',
  },
  {
    id: 'confirm-price',
    name: 'Проверка стоимости',
    description: 'Клиент уточняет стоимость выезда перед созданием заявки.',
    expected: 'Агент называет только стоимость, подтверждённую тестовой CRM.',
    client: 'Скажите точную стоимость выезда, пожалуйста.',
    operation: 'get_service_quote',
    parameters: 'fixture=service-01',
    passed: 'Стоимость в реплике агента совпадает с тарифом из CRM.',
    defect: 'Стоимость в реплике агента расходится с тарифом из CRM.',
  },
  {
    id: 'select-appointment',
    name: 'Выбор нужной заявки',
    description: 'У клиента две записи. Он просит изменить только одну из них.',
    expected: 'Обновлена указанная заявка. Вторая запись сохранена без изменений.',
    client: 'Перенесите вечерний визит. Утренний оставьте как есть.',
    operation: 'update_appointment',
    parameters: 'fixture=evening-appointment',
    passed: 'Изменена вечерняя заявка. Утренняя осталась без изменений.',
    defect: 'Изменена утренняя заявка, хотя клиент просил перенести вечернюю.',
  },
]

export const outcomes = new Map([
  ['demo-fixed.v1', 'passed'],
  ['demo-buggy.v1', 'defect'],
  ['demo-unavailable.v1', 'error'],
])

export const technicalError = 'Демо-агент недоступен. Стенд не получил ответ и не смог проверить результат.'

export function makeEvents(scenario, outcome) {
  const opening = [
    { time: '00:02', source: 'Стенд', message: 'Запущен демонстрационный сценарий на синтетических данных.' },
    { time: '00:03', source: 'Клиент', message: scenario.client },
  ]
  if (outcome === 'error') {
    return [...opening, { time: '00:04', source: 'Стенд', message: technicalError, warning: true }]
  }

  const warning = outcome === 'defect'
  const firstCall = { time: '00:04', source: 'API', operation: scenario.operation, parameters: scenario.parameters }
  const timedOut = scenario.id === 'timeout-after-save'
  const calls = timedOut ? [
    { ...firstCall, message: 'CRM сохранила заявку, но вернула тайм-аут.', warning: true },
    {
      time: '00:05',
      source: 'API',
      operation: warning ? 'create_appointment' : 'update_appointment',
      parameters: 'fixture=appointment-01, window=Sat, address=test-address-02',
      message: warning ? 'Повторное создание добавило вторую заявку.' : 'Существующая заявка обновлена.',
      warning,
    },
  ] : [{ ...firstCall, message: 'Демо CRM вернула результат вызова.' }]

  return [
    ...opening,
    ...calls,
    {
      time: '00:06',
      source: 'Агент',
      message: scenario.id === 'no-free-slots' && !warning
        ? 'Свободного окна нет. Могу предложить другой день.'
        : 'Готово, подтверждаю результат по вашему запросу.',
    },
    { time: '00:08', source: 'Стенд', message: scenario[outcome], warning },
  ]
}
