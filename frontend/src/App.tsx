import { useEffect, useMemo, useRef, useState } from 'react'
import { createPlatformApi, messageOf, PlatformError } from './api/poligon'
import type { PlatformApi } from './api/poligon'
import type { Profile } from './api/platform.generated'
import { useLoad } from './api/useLoad'
import { AuthPage } from './components/AuthPage'
import { DataNotice } from './components/DataNotice'
import { Header } from './components/Header'
import { LandingPage } from './components/LandingPage'
import { OverviewHero } from './components/OverviewPage'
import { ProjectCreationForm } from './components/ProjectCreationForm'
import { ProjectWorkspace } from './components/ProjectWorkspace'

type Auth =
  | { kind: 'loading' }
  | { kind: 'guest'; notice?: string }
  | { kind: 'error'; error: string }
  | { kind: 'ready'; profile: Profile }

const currentRoute = () => window.location.hash.slice(1)

export function App() {
  const [state, setState] = useState<Auth>({ kind: 'loading' })
  const [authRevision, setAuthRevision] = useState(0)
  const [logoutError, setLogoutError] = useState('')
  const [loggingOut, setLoggingOut] = useState(false)
  const logoutPending = useRef(false)
  const [route, setRoute] = useState(currentRoute)

  const api = useMemo(() => createPlatformApi(() => {
    setState(previous => previous.kind === 'ready'
      ? { kind: 'guest', notice: 'Сессия истекла. Войдите снова.' } : previous)
  }), [])

  useEffect(() => {
    const change = () => setRoute(currentRoute())
    window.addEventListener('hashchange', change)
    return () => window.removeEventListener('hashchange', change)
  }, [])

  useEffect(() => {
    if (route === 'how-it-works') {
      const guide = document.getElementById(route)
      guide?.scrollIntoView()
      guide?.focus({ preventScroll: true })
      return
    }
    if (route) {
      window.scrollTo(0, 0)
      document.getElementById('main')?.focus({ preventScroll: true })
    }
  }, [route])

  useEffect(() => {
    const controller = new AbortController()
    void api.profile(controller.signal).then(profile => {
      if (!controller.signal.aborted) setState({ kind: 'ready', profile })
    }).catch(error => {
      if (controller.signal.aborted) return
      setState(error instanceof PlatformError && error.status === 401
        ? { kind: 'guest' } : { kind: 'error', error: messageOf(error) })
    })
    return () => controller.abort()
  }, [api, authRevision])

  function navigate(next: string) {
    setRoute(next)
    window.location.hash = next
  }

  async function logout(profile: Profile) {
    if (logoutPending.current) return
    logoutPending.current = true
    setLoggingOut(true)
    setLogoutError('')
    try {
      await api.logout(profile.csrf_token)
      setState({ kind: 'guest', notice: 'Вы вышли из аккаунта.' })
      navigate('overview')
    } catch (error) {
      if (!(error instanceof PlatformError && error.status === 401)) setLogoutError(messageOf(error))
    } finally {
      logoutPending.current = false
      setLoggingOut(false)
    }
  }

  const profile = state.kind === 'ready' ? state.profile : undefined
  const showLanding = route === 'home' || route === 'how-it-works' || (!route && !profile)
  const section = route === 'scenarios' ? 'scenarios'
    : route === 'history' || route.startsWith('run/') ? 'history' : 'overview'

  function retryProfile() {
    setState({ kind: 'loading' })
    setAuthRevision(value => value + 1)
  }

  function onAuthenticated() {
    navigate('overview')
    retryProfile()
  }

  function onProjectCreated(projectId: string) {
    setState(previous => previous.kind === 'ready' ? {
      kind: 'ready',
      profile: { ...previous.profile, project_roles: [...previous.profile.project_roles, { project_id: projectId, role: 'owner' }] },
    } : previous)
  }

  return (
    <>
      <a className="skip-link" href="#main" onClick={event => {
        event.preventDefault()
        document.getElementById('main')?.focus()
      }}>Перейти к содержимому</a>
      <Header section={section} publicPage={showLanding} signedIn={Boolean(profile)} name={profile?.name} loggingOut={loggingOut}
        onLogout={() => { if (profile) void logout(profile) }} />
      <main id="main" className="container workspace" tabIndex={-1}>
        {showLanding && <LandingPage signedIn={Boolean(profile)} />}
        {!showLanding && state.kind === 'loading' && <p className="notice" role="status">Проверяем вход в Platform…</p>}
        {!showLanding && (state.kind === 'guest' || state.kind === 'error') && <AuthPage
          key={route === 'register' ? 'register' : 'login'} registration={route === 'register'}
          api={api} onAuthenticated={onAuthenticated}
          notice={state.kind === 'guest' ? state.notice : undefined}
          connection={state.kind === 'error' ? { error: state.error, retry: retryProfile } : undefined} />}
        {!showLanding && profile && <>
          {logoutError && <p className="notice notice-error" role="alert">Не удалось выйти. {logoutError}</p>}
          <ProjectSelection key={profile.id} api={api} profile={profile} route={route} navigate={navigate}
            onProjectCreated={onProjectCreated} />
        </>}
      </main>
    </>
  )
}

const roleNames = { owner: 'Владелец', editor: 'Редактор', viewer: 'Просмотр' }

function ProjectSelection({ api, profile, route, navigate, onProjectCreated }: {
  api: PlatformApi; profile: Profile; route: string; navigate: (next: string) => void
  onProjectCreated: (id: string) => void
}) {
  const selectionKey = 'poligon-platform:project:' + profile.id
  const [selectedId, setSelectedId] = useState(() => {
    try {
      return sessionStorage.getItem(selectionKey) ?? ''
    } catch {
      return ''
    }
  })
  const [revision, setRevision] = useState(0)
  const [creating, setCreating] = useState(false)
  const projectPicker = useRef<HTMLSelectElement>(null)
  const projects = useLoad(api.projects, revision)
  const project = projects.data?.find(item => item.id === selectedId)
    ?? (projects.data?.length === 1 ? projects.data[0] : undefined)
  const role = profile.project_roles.find(item => item.project_id === project?.id)?.role

  function selectProject(id: string) {
    setSelectedId(id)
    try {
      sessionStorage.setItem(selectionKey, id)
    } catch {
      // The project remains selected for the lifetime of this page.
    }
  }

  return <>
    <DataNotice resource={projects} label="Не удалось загрузить проекты" />
    {projects.error && <button className="secondary" onClick={() => setRevision(value => value + 1)}>Обновить проекты</button>}
    {Boolean(projects.data?.length) && <div className="project-bar panel">
      <label>Проект
        <select ref={projectPicker} value={project?.id ?? ''} onChange={event => {
          selectProject(event.target.value)
          if (project && route.startsWith('run/')) navigate('history')
        }}>
          <option value="" disabled>Выберите проект</option>
          {projects.data?.map(item => <option key={item.id} value={item.id}>{item.name}</option>)}
        </select>
      </label>
      {role && <span>{roleNames[role]}</span>}
    </div>}
    {!project && projects.data && <OverviewHero
      description={projects.data.length
        ? 'Выберите проект, чтобы настроить и создать прогон.'
        : 'Чтобы создать первый прогон, создайте проект или попросите владельца добавить вас в существующий.'}
      onStart={() => {
        if (projectPicker.current) projectPicker.current.focus()
        else setCreating(true)
      }} />}
    {creating && <ProjectCreationForm api={api} csrfToken={profile.csrf_token} onClose={() => setCreating(false)}
      onCreated={id => {
        onProjectCreated(id)
        selectProject(id)
        setCreating(false)
        setRevision(value => value + 1)
        navigate('overview')
      }} />}
    {project && <ProjectWorkspace key={project.id} api={api} profile={profile} project={project}
      canWrite={role === 'owner' || role === 'editor'} route={route} navigate={navigate} />}
  </>
}
