import { useEffect, useRef, useState } from 'react';
import { FileUp, LogIn, Plus, RefreshCw, Trash2, X } from 'lucide-react';
import type { ConfigPatch, ConfigSummary } from '../types/sidexis';

const platforms = ['Antigravity', 'OpenAI / Codex', 'Claude', 'Gemini CLI', 'GitHub Copilot',
  'Cursor', 'Kimi', 'Qwen', 'Windsurf', 'Z.ai', 'MiniMax', 'Kilo Code', 'OpenCode', '其他'];
const field = 'min-w-0 w-full rounded-md border border-white/15 bg-black/20 px-2 py-1.5 text-[12px]';
const button = 'inline-flex items-center justify-center gap-1 rounded-md bg-white/10 p-1.5 hover:bg-white/15';
const emptyPool = () => ({ pool: '', models: '', remaining: '', unit: 'percent', reset: '', shared: false });
type Props = { config: ConfigSummary; update: (patch: ConfigPatch) => Promise<string | null> };

export function SubscriptionSettings({ config, update }: Props) {
  const [target, setTarget] = useState<string | null>(null);
  const [provider, setProvider] = useState(platforms[0]);
  const [account, setAccount] = useState('');
  const [pools, setPools] = useState([emptyPool()]);
  const [observed, setObserved] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const file = useRef<HTMLInputElement>(null);
  const [logins, setLogins] = useState<string[]>([]);
  const [pending, setPending] = useState('');
  const active = useRef(false);
  const bridge = window.go?.main?.App;
  useEffect(() => {
    if (!config.privacyMode) void bridge?.SubscriptionLogins?.().then(setLogins).catch(() => setLogins([]));
    return () => { if (active.current) void bridge?.CancelSubscriptionLogin?.(); };
  }, [bridge, config.privacyMode]);
  const login = async (platform: string, id = '') => {
    if (!bridge?.LoginSubscription || active.current) return;
    active.current = true;
    setPending(platform);
    setError('');
    try {
      await bridge.LoginSubscription(platform, id);
      setTarget(null);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      active.current = false;
      setPending('');
    }
  };
  const begin = (id = '', platform = platforms[0], alias = '') => {
    setTarget(id);
    setProvider(platform);
    setAccount(alias);
    setPools([emptyPool()]);
    setError('');
    setObserved('');
  };
  const submit = async (change: ConfigPatch['subscriptionChange']) => {
    setBusy(true);
    const message = await update({ subscriptionChange: change });
    setBusy(false);
    setError(message || '');
    if (!message) setTarget(null);
  };
  const read = async (selected: File) => {
    if (selected.size > 65536) return setError('额度文件超过 64 KB');
    try {
      await submit({ id: target || undefined, document: await selected.text() });
    } catch { setError('无法读取额度文件'); }
  };
  if (pending && !config.privacyMode) return <div className="flex items-center justify-between gap-1 text-[12px]">
    <span role="status">{pending} · 等待浏览器授权</span>
    <button type="button" className={button} onClick={() => void bridge?.CancelSubscriptionLogin?.()}><X size={14}/>取消登录</button>
  </div>;
  return <fieldset disabled={busy} className="min-w-0 space-y-2 text-[12px] text-[#E2E8F0]">
    {!config.privacyMode && target === null && logins.map(s => <button key={s} type="button" className={`${button} w-full text-sky-300`} onClick={() => void login(s)}><LogIn size={14}/>{s} 登录导入</button>)}
    {config.subscriptions?.map(a => <div key={a.id} className="flex items-center gap-2 border-b border-white/10 pb-2">
      <div className="min-w-0 flex-1 break-words"><span className="text-sky-300">{a.provider}</span> · {a.account}
        {a.linked && !config.privacyMode && <div className="text-slate-300">官方登录 · {a.plan || '套餐未知'}</div>}
      </div>
      <button type="button" className={button} title={a.linked ? '重新登录刷新' : '刷新此账号'} aria-label={`刷新订阅 ${a.account}`} disabled={config.privacyMode || (a.linked && !logins.includes(a.provider))}
        onClick={() => a.linked ? void login(a.provider, a.id) : begin(a.id, a.provider, a.account)}><RefreshCw size={14} /></button>
      <button type="button" className={button} title="移除此账号" aria-label={`移除订阅 ${a.account}`}
        onClick={() => void submit({ id: a.id, remove: true })}><Trash2 size={14} /></button>
    </div>)}
    {error && !config.privacyMode && <div role="alert" className="text-rose-300">{error}</div>}
    {!config.privacyMode && (target === null ? <button type="button" className={button} onClick={() => begin()}><Plus size={14} /> 导入订阅账号</button> : <>
      <div className="flex items-center justify-between gap-1">
        <strong>{target ? '刷新账号全部额度池' : '导入单个账号'}</strong>
        <button type="button" className={button} onClick={() => file.current?.click()}><FileUp size={14}/> 选择 JSON</button>
        <input type="file" ref={file} hidden accept=".json" aria-label="订阅额度文件" onChange={e => {
          const selected = e.target.files?.[0];
          e.target.value = '';
          if (selected) void read(selected);
        }} />
        <button type="button" className={button} aria-label="取消导入" onClick={() => setTarget(null)}><X size={14} /></button>
      </div>
      <form className="space-y-2" onSubmit={e => {
        e.preventDefault();
        const document = JSON.stringify({ provider, account: account.trim(), observedAt: new Date(observed).toISOString(),
          pools: pools.map(p => ({ pool: p.pool.trim(), models: p.models.split(/[,，、]/).map(s => s.trim()).filter(Boolean),
            unit: p.unit, shared: p.shared, remaining: p.remaining ? Number(p.remaining) : null,
            resetAt: p.reset ? new Date(p.reset).toISOString() : null })) });
        void submit({ id: target || undefined, document });
      }}>
        <div className="flex gap-1">
          <select className={field} aria-label="订阅平台" value={provider} disabled={!!target} onChange={e => setProvider(e.target.value)}>
            {platforms.map(s => <option key={s} value={s}>{s === 'Antigravity' ? '反重力 · Gemini' : s}</option>)}
          </select>
          <input className={field} aria-label="账号别名" placeholder="账号别名" required disabled={!!target} value={account} onChange={e => setAccount(e.target.value)} />
        </div>
        {!target && logins.includes(provider) && <button type="button" className={`${button} w-full text-sky-300`} onClick={() => void login(provider)}><LogIn size={14}/>登录导入</button>}
        <label className="block text-slate-300">采集时间 · 本地时间<input className={field} type="datetime-local" required value={observed} onChange={e => setObserved(e.target.value)} /></label>
        {pools.map((p, i) => {
          const edit = (part: Partial<typeof p>) => setPools(pools.map((v, n) => n === i ? { ...v, ...part } : v));
          return <div key={i} className="space-y-1 border-t border-white/10 pt-2">
            <div className="flex items-center gap-1">
              <input className={field} required placeholder="额度池 / 窗口" aria-label="额度池名称" value={p.pool} onChange={e => edit({ pool: e.target.value })} />
              <label className="flex shrink-0 gap-1"><input type="checkbox" checked={p.shared} onChange={e => edit({shared:e.target.checked})} />共享</label>
              {pools.length > 1 && <button type="button" className={button} aria-label="移除额度池" onClick={() => setPools(pools.filter((_, n) => n !== i))}><X size={12}/></button>}
            </div>
            <input className={field} aria-label="模型列表" placeholder="模型名称，可用逗号分隔" value={p.models} onChange={e => edit({ models: e.target.value })} />
            <div className="flex gap-1">
              <input className={field} type="number" min="0" step="any" placeholder="剩余 · 未知留空" aria-label="剩余额度" value={p.remaining} onChange={e => edit({ remaining: e.target.value })} />
              <select className={field} aria-label="额度单位" value={p.unit} onChange={e => edit({ unit: e.target.value })}>
                <option value="percent">%</option><option value="requests">次</option><option value="credits">积分</option><option value="tokens">Token</option><option value="usd">美元</option>
              </select>
            </div>
            <label className="block text-slate-300">重置时间 · 可选<input className={field} type="datetime-local" value={p.reset} onChange={e => edit({ reset: e.target.value })} /></label>
          </div>;
        })}
        <div className="flex justify-between">
          <button type="button" className={button} onClick={() => setPools([...pools, emptyPool()])}><Plus size={14}/> 添加额度池</button>
          <button type="submit" className={`${button} text-sky-300`}><FileUp size={14}/> {target ? '确认刷新' : '确认导入'}</button>
        </div>
      </form>
    </>)}
  </fieldset>;
}
