import logo from '../assets/poligon-logo.png'
import { navigation } from '../data/navigation'
import type { Section } from '../types/poligon'

export function Header({ section, publicPage, signedIn, name, onLogout, loggingOut }: {
  section: Section
  publicPage: boolean
  signedIn: boolean
  name?: string
  onLogout: () => void
  loggingOut: boolean
}) {
  return (
    <header className="site-header">
      <div className="container header-inner">
        <a className="brand" href="#home">
          <img className="brand-logo" src={logo} alt="" width="44" height="44" />
          <span>ПОЛИГОН</span>
        </a>
        {signedIn && !publicPage ? <>
          <nav aria-label="Основная навигация">
            {navigation.map(({ section: id, label }) => (
              <a key={id} href={'#' + id} aria-current={id === section ? 'page' : undefined}>{label}</a>
            ))}
          </nav>
          <div className="header-account">
            {name && <span>{name}</span>}
            <button type="button" className="secondary" disabled={loggingOut} onClick={onLogout}>
              {loggingOut ? 'Выходим…' : 'Выйти'}
            </button>
          </div>
        </> : <div className="header-account">
          {signedIn
            ? <a className="secondary public-account-link" href="#overview">Открыть стенд</a>
            : <a className="secondary public-account-link" href="#login">Войти</a>}
        </div>}
      </div>
    </header>
  )
}
