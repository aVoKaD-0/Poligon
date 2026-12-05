import { loginUrl } from '../api/poligon'

function providerRegistrationUrl(value: string | undefined) {
  if (!value?.trim()) return undefined

  try {
    const url = new URL(value.trim())
    const local = ['localhost', '127.0.0.1', '[::1]'].includes(url.hostname)
    if (url.username || url.password) return undefined
    if (url.protocol === 'https:' || (import.meta.env.DEV && url.protocol === 'http:' && local)) {
      return url.href
    }
  } catch {
    return undefined
  }
}

const registrationUrl = providerRegistrationUrl(import.meta.env.VITE_REGISTRATION_URL)

export function AuthPage({ registration, notice, connection }: {
  registration: boolean
  notice?: string
  connection?: { error: string; retry: () => void }
}) {
  return (
    <section className="panel auth-panel" aria-labelledby="auth-title">
      <h1 id="auth-title">{registration ? 'Регистрация в ПОЛИГОНЕ' : 'Вход в ПОЛИГОН'}</h1>
      <p className="auth-intro">{registration
        ? 'Создайте аккаунт у провайдера Platform, затем войдите, чтобы открыть доступные вам проекты.'
        : 'Войдите в аккаунт, чтобы открыть проекты и результаты прогонов.'}</p>
      {notice && <p className="notice" role="status">{notice}</p>}
      {connection && <div className="auth-error">
        <p className="notice notice-error" role="alert">{connection.error}</p>
        <button className="secondary" type="button" onClick={connection.retry}>Проверить подключение</button>
      </div>}
      {registration ? <>
        {!registrationUrl && <p className="auth-registration-content">
          Откройте страницу входа Platform и выберите «Регистрация». Если такой ссылки нет, попросите доступ у администратора проекта.
        </p>}
        <div className="auth-actions">
          <a className="primary" href={registrationUrl ?? loginUrl} referrerPolicy={registrationUrl ? 'no-referrer' : undefined}>
            {registrationUrl ? 'Создать аккаунт' : 'Открыть Platform'}
          </a>
          <a className="secondary" href="#login">У меня есть аккаунт</a>
        </div>
      </> : <div className="auth-actions">
        <a className="primary" href={loginUrl}>Войти</a>
        <a className="secondary" href="#register">Регистрация</a>
      </div>}
    </section>
  )
}
