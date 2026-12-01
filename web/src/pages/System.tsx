// Sistema (Administração): endereços que o Coruja usa para falar com o mundo de fora, configurados aqui em vez de no código.
import { useCallback, useEffect, useState } from 'react'
import { api, ApiError } from '../api'
import { Button, Card, ErrorBox, Field, Input } from '../ui'
import { confirmar } from '../Dialogs'

type Cfg = { oauth_broker_url: string; base_url: string }

export default function System() {
  const [cfg, setCfg] = useState<Cfg>({ oauth_broker_url: '', base_url: '' })
  const [saved, setSaved] = useState<Cfg | null>(null)
  const [err, setErr] = useState('')
  const [msg, setMsg] = useState('')
  const [busy, setBusy] = useState(false)
  const [test, setTest] = useState<{ ok: boolean; detail: string } | null>(null)
  const [testing, setTesting] = useState(false)
  const load = useCallback(() => {
    api<Cfg>('GET', '/api/system/settings').then((c) => { setCfg(c); setSaved(c) }).catch((x) => setErr((x as ApiError).message))
  }, [])
  useEffect(() => { load() }, [load])

  const brokerChanged = !!saved && cfg.oauth_broker_url.trim().replace(/\/+$/, '') !== saved.oauth_broker_url
  async function runTest() {
    setTest(null); setErr(''); setTesting(true)
    try { setTest(await api<{ ok: boolean; detail: string }>('POST', '/api/system/oauth-broker/test', { url: cfg.oauth_broker_url })) }
    catch (x) { setTest({ ok: false, detail: (x as ApiError).message }) } finally { setTesting(false) }
  }
  async function save() {
    setErr(''); setMsg('')
    if (brokerChanged && !cfg.oauth_broker_url.trim() && !(await confirmar({ title: 'Desligar o login das nuvens?', message: 'Sem o endereço de retorno, o botão “Entrar com…” do Google Drive, do OneDrive e do Dropbox deixa de funcionar. As contas já conectadas continuam enviando backups normalmente.', confirmLabel: 'Desligar', danger: true }))) return
    if (brokerChanged && cfg.oauth_broker_url.trim() && !test?.ok && !(await confirmar({ title: 'Salvar sem testar?', message: 'O endereço de retorno novo não foi testado (ou o teste falhou). Se ele não servir as páginas de retorno, ninguém consegue conectar uma nuvem até ele ser corrigido.', confirmLabel: 'Salvar assim mesmo', danger: true }))) return
    setBusy(true)
    try { const r = await api<Cfg>('PUT', '/api/system/settings', cfg); setCfg(r); setSaved(r); setTest(null); setMsg('Configuração salva.') }
    catch (x) { setErr((x as ApiError).message) } finally { setBusy(false) }
  }

  return (
    <div className="space-y-6">
      <div>
        <h1 className="text-2xl font-semibold">Sistema</h1>
        <p className="text-sm text-muted">Endereços que o Coruja Backup usa fora daqui.</p>
      </div>
      <ErrorBox message={err} />
      {msg && <div className="rounded-lg border border-ok/40 bg-ok/10 px-3 py-2 text-sm text-ok">{msg}</div>}
      <Card>
        <h2 className="mb-1 font-semibold">Login das nuvens</h2>
        <p className="mb-4 max-w-3xl text-sm text-muted">
          Ao conectar o Google Drive, o OneDrive ou o Dropbox pelo botão “Entrar com…”, o provedor devolve a pessoa para uma página pública de retorno,
          que entrega a autorização a esta janela. O endereço precisa ser exatamente o cadastrado nos aplicativos de login do Coruja Backup:
          o do projeto é <button type="button" className="font-mono text-primary hover:underline" onClick={() => { setCfg({ ...cfg, oauth_broker_url: 'https://corujabackup.com.br' }); setTest(null) }}>https://corujabackup.com.br</button>.
          As contas já conectadas não dependem dele.
        </p>
        <div className="max-w-2xl space-y-3">
          <Field label="Endereço de retorno do login" hint="Só o endereço do site, sem caminho (as páginas /oauth/google/callback, /oauth/microsoft/callback e /oauth/dropbox/callback ficam nele). Vazio = login pelo botão desligado.">
            <Input className="font-mono" value={cfg.oauth_broker_url} placeholder="https://" onChange={(e) => { setCfg({ ...cfg, oauth_broker_url: e.target.value }); setTest(null) }} />
          </Field>
          <div className="flex flex-wrap items-center gap-2">
            <Button type="button" variant="ghost" onClick={runTest} disabled={testing || !cfg.oauth_broker_url.trim()}>{testing ? 'Testando…' : 'Testar endereço'}</Button>
            <span className="text-xs text-muted">Confere se as três páginas de retorno respondem nesse endereço.</span>
          </div>
          {test && <div className={`rounded-lg border px-3 py-2 text-sm ${test.ok ? 'border-ok/40 bg-ok/10 text-ok' : 'border-danger/40 bg-danger/10 text-danger'}`}>{test.ok ? 'Endereço aprovado: ' : 'Não passou: '}{test.detail}</div>}
        </div>
      </Card>
      <Card>
        <h2 className="mb-1 font-semibold">Endereço público do sistema (opcional)</h2>
        <p className="mb-4 max-w-3xl text-sm text-muted">Usado para colocar o link “Ver o log completo” nos e-mails e mensagens. Ex.: https://backup.suaempresa.com.br</p>
        <div className="max-w-2xl">
          <Field label="Endereço deste painel">
            <Input value={cfg.base_url} placeholder="https://" onChange={(e) => setCfg({ ...cfg, base_url: e.target.value })} />
          </Field>
        </div>
      </Card>
      <div><Button onClick={save} disabled={busy}>{busy ? 'Salvando…' : 'Salvar'}</Button></div>
    </div>
  )
}
