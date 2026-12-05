import { useState } from 'react'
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

export function AuthPage({ notice, connection }: {
  notice?: string
  connection?: { error: string; retry: () => void }
}) {
  const [registrationOpen, setRegistrationOpen] = useState(false)

  return (
    <section className="panel auth-panel" aria-labelledby="auth-title">
      <h1 id="auth-title">Вход в ПОЛИГОН</h1>
      <p className="auth-intro">Войдите в аккаунт, чтобы открыть проекты и результаты прогонов.</p>
      {notice && <p className="notice" role="status">{notice}</p>}
      {connection && <div className="auth-error">
        <p className="notice notice-error" role="alert">{connection.error}</p>
        <button className="secondary" type="button" onClick={connection.retry}>Проверить подключение</button>
      </div>}
      <div className="auth-actions">
        <a className="primary" href={loginUrl}>Войти</a>
        {registrationUrl
          ? <a className="secondary" href={registrationUrl} referrerPolicy="no-referrer">Регистрация</a>
          : <>
            <button type="button" className="secondary" aria-expanded={registrationOpen}
              aria-controls="registration-help" onClick={() => setRegistrationOpen(!registrationOpen)}>
              Регистрация
            </button>
            <div id="registration-help" className="auth-registration-content" hidden={!registrationOpen}>
              <p>Откройте страницу входа Platform и выберите «Регистрация». Если такой ссылки нет, попросите доступ у администратора проекта.</p>
              <a href={loginUrl}>Перейти на страницу Platform</a>
            </div>
          </>}
      </div>
    </section>
  )
}
