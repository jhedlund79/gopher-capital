import { HealthPanel } from './components/HealthPanel'

export default function App() {
  return (
    <main className="min-h-screen bg-slate-950 text-slate-100">
      <div className="mx-auto max-w-3xl px-6 py-12">
        <header className="mb-8">
          <h1 className="text-2xl font-semibold">MicroTrader AI</h1>
          <p className="mt-1 inline-block rounded bg-amber-500/15 px-2 py-0.5 text-xs font-medium text-amber-300">
            SIMULATION ONLY · no real-money trading
          </p>
        </header>
        <section className="rounded-lg border border-slate-800 bg-slate-900 p-6">
          <h2 className="mb-4 text-lg font-medium">System status</h2>
          <HealthPanel />
        </section>
      </div>
    </main>
  )
}
