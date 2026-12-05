import { useRef, useState } from 'react'
import type { FormEvent } from 'react'
import { messageOf } from '../api/poligon'
import type { PlatformApi } from '../api/poligon'

export function AuthPage({ registration, api, onAuthenticated, notice, connection }: {
  registration: boolean
  api: PlatformApi
  onAuthenticated: () => void
  notice?: string
  connection?: { error: string; retry: () => void }
}) {
  const pending = useRef(false)
  const [submitting, setSubmitting] = useState(false)
  const [error, setError] = useState('')

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (pending.current) return

    const fields = new FormData(event.currentTarget)
    const username = String(fields.get('username') ?? '').trim().toLowerCase()
    const password = String(fields.get('password') ?? '')
    const name = String(fields.get('name') ?? '').trim()
    if (!/^[a-z0-9][a-z0-9_.-]{2,31}$/.test(username)) {
      setError('Логин должен начинаться с латинской буквы или цифры и содержать от 3 до 32 символов. Можно использовать точку, дефис и подчёркивание.')
      return
    }
    const passwordLength = Array.from(password).length
    if (passwordLength < 15 || passwordLength > 128) {
      setError('Пароль должен содержать от 15 до 128 символов.')
      return
    }
    if (registration && (Array.from(name).length > 80 || /\p{Cc}/u.test(name))) {
      setError('Укажите имя длиной до 80 символов.')
      return
    }
    if (registration && password !== fields.get('confirmation')) {
      setError('Пароли не совпадают.')
      return
    }

    pending.current = true
    setSubmitting(true)
    setError('')
    try {
      if (registration) await api.register({ username, password, ...(name ? { name } : {}) })
      else await api.login({ username, password })
      onAuthenticated()
    } catch (error) {
      setError(messageOf(error))
    } finally {
      pending.current = false
      setSubmitting(false)
    }
  }

  return (
    <section className="panel auth-panel" aria-labelledby="auth-title">
      <h1 id="auth-title">{registration ? 'Регистрация в ПОЛИГОНЕ' : 'Вход в ПОЛИГОН'}</h1>
      <p className="auth-intro">{registration
        ? 'Создайте аккаунт, чтобы открыть рабочую область.'
        : 'Войдите в аккаунт, чтобы открыть проекты и результаты прогонов.'}</p>
      {notice && <p className="notice" role="status">{notice}</p>}
      {connection && <div className="auth-error">
        <p className="notice notice-error" role="alert">{connection.error}</p>
        <button className="secondary" type="button" onClick={connection.retry}>Проверить подключение</button>
      </div>}
      <form className="auth-form" onSubmit={submit} method="post">
        <fieldset disabled={submitting}>
          <label>Логин
            <input name="username" autoComplete="username" autoCapitalize="none" spellCheck={false}
              aria-describedby={registration ? 'username-help' : undefined} required />
            {registration && <span id="username-help">3–32 символа. Латинские буквы и цифры, также можно использовать точку, дефис и подчёркивание.</span>}
          </label>
          {registration && <label>Имя (необязательно)
            <input name="name" autoComplete="name" />
          </label>}
          <label>Пароль
            <input name="password" type="password" autoComplete={registration ? 'new-password' : 'current-password'}
              aria-describedby={registration ? 'password-help' : undefined} required />
            {registration && <span id="password-help">От 15 до 128 символов.</span>}
          </label>
          {registration && <label>Повторите пароль
            <input name="confirmation" type="password" autoComplete="new-password" required />
          </label>}
        </fieldset>
        {error && <p className="notice notice-error" role="alert">{error}</p>}
        <div className="auth-actions">
          <button type="submit" className="primary" disabled={submitting}>
            {registration ? (submitting ? 'Создаём аккаунт…' : 'Создать аккаунт') : (submitting ? 'Входим…' : 'Войти')}
          </button>
          {!submitting && <a className="secondary" href={registration ? '#login' : '#register'}>
            {registration ? 'У меня есть аккаунт' : 'Регистрация'}
          </a>}
        </div>
      </form>
    </section>
  )
}
