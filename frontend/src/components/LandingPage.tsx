import logo from '../assets/poligon-logo.png'
import './landing.css'

const steps = [
  {
    title: 'Выберите агента и сценарий',
    description: 'Возьмите опубликованную версию агента и задайте ситуацию для проверки. Например, клиент хочет перенести выезд мастера.',
  },
  {
    title: 'Запустите испытание',
    description: 'ПОЛИГОН имитирует клиента, а агент отвечает и выполняет действия в изолированной тестовой среде.',
  },
  {
    title: 'Изучите отчёт',
    description: 'Сверьте диалог, вызовы инструментов и результаты проверок. Так видно, выполнил ли агент обещанное.',
  },
]

export function LandingPage({ signedIn }: { signedIn: boolean }) {
  const actionHref = signedIn ? '#overview' : '#register'
  const actionLabel = signedIn ? 'Открыть стенд' : 'Уже попробовать'

  return (
    <>
      <section className="landing-hero" aria-labelledby="landing-title">
        <div className="landing-content">
          <h1 id="landing-title">Испытательный стенд <span>для ИИ-агентов</span></h1>
          <p>ПОЛИГОН помогает проверять текстовых и голосовых ИИ-агентов. Воспроизведите рабочую ситуацию с клиентом и посмотрите, что агент ответил и какие действия выполнил.</p>
          <div className="landing-actions">
            <a className="primary" href={actionHref}>{actionLabel}</a>
            <a className="secondary" href="#how-it-works">Как это работает</a>
          </div>
        </div>
        <div className="landing-visual" aria-hidden="true">
          <img src={logo} alt="" width="336" height="336" />
        </div>
      </section>
      <section className="landing-guide" aria-labelledby="how-it-works">
        <h2 id="how-it-works" tabIndex={-1}>Как это работает</h2>
        <ol>
          {steps.map(step => (
            <li className="panel" key={step.title}>
              <h3>{step.title}</h3>
              <p>{step.description}</p>
            </li>
          ))}
        </ol>
        <a className="primary" href={actionHref}>{actionLabel}</a>
      </section>
    </>
  )
}
