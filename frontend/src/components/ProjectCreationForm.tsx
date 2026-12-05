import { useEffect, useRef, useState } from 'react'
import type { FormEvent } from 'react'
import { messageOf } from '../api/poligon'
import type { PlatformApi } from '../api/poligon'

export function ProjectCreationForm({ api, csrfToken, onCreated, onClose }: {
  api: PlatformApi
  csrfToken: string
  onCreated: (id: string) => void
  onClose: () => void
}) {
  const dialog = useRef<HTMLDialogElement>(null)
  const submitting = useRef(false)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState('')

  useEffect(() => {
    const element = dialog.current
    element?.showModal()
    return () => element?.close()
  }, [])

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (submitting.current) return
    const name = String(new FormData(event.currentTarget).get('name') ?? '').trim()
    if (!name || new TextEncoder().encode(name).length > 200) {
      setError('Введите название проекта. Если название слишком длинное, сократите его.')
      return
    }
    submitting.current = true
    setPending(true)
    setError('')
    try {
      const project = await api.createProject({ name }, csrfToken)
      onCreated(project.id)
    } catch (error) {
      setError('Не удалось создать проект. ' + messageOf(error))
    } finally {
      submitting.current = false
      setPending(false)
    }
  }

  return <dialog ref={dialog} aria-labelledby="create-project-title" onCancel={event => {
    event.preventDefault()
    if (!pending) onClose()
  }}>
    <form onSubmit={submit}>
      <h2 id="create-project-title">Сначала создайте проект</h2>
      <p>Прогоны сохраняются в проекте. После создания подготовьте в нём версии агента, сценария и оценщика.</p>
      {error && <p className="notice notice-error" role="alert">{error}</p>}
      <label>Название проекта<input name="name" required maxLength={200} disabled={pending} /></label>
      <div className="form-actions">
        <button className="secondary" type="button" disabled={pending} onClick={onClose}>Отмена</button>
        <button className="primary" type="submit" disabled={pending}>{pending ? 'Создаём…' : 'Создать проект'}</button>
      </div>
    </form>
  </dialog>
}
