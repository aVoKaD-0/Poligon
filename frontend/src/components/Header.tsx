import logo from '../assets/poligon-logo.png'
import { navigation } from '../data/navigation'
import type { Section } from '../types/poligon'

export function Header({ section }: { section: Section }) {
  return (
    <header className="site-header">
      <div className="container header-inner">
        <a className="brand" href="#overview">
          <img className="brand-logo" src={logo} alt="" width="44" height="44" />
          <span>ПОЛИГОН</span>
        </a>
        <span className="mode-label" title="Испытания проходят на синтетических данных">Демо-режим</span>
        <nav aria-label="Основная навигация">
          {navigation.map(({ section: id, label }) => (
            <a key={id} href={'#' + id} aria-current={id === section ? 'page' : undefined}>{label}</a>
          ))}
        </nav>
      </div>
    </header>
  )
}
