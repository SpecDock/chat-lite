import { useCallback, useEffect, useRef, useState } from 'react';
import {
  Activity, Box, Cpu, HardDrive, Image as ImageIcon, Loader2, Network, RefreshCw, Server, Users, WifiOff,
} from 'lucide-react';
import { api } from '../../shared/api/client';
import type { MonitorPayload, MonitorSandbox, MonitorServer, MonitorSnapshot } from '../../shared/types';
import './admin-monitor.css';

function formatBytes(value: number | undefined) {
  if (!Number.isFinite(value) || !value || value < 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let size = value;
  let index = 0;
  while (size >= 1024 && index < units.length - 1) {
    size /= 1024;
    index += 1;
  }
  const digits = index === 0 ? 0 : size >= 100 ? 0 : size >= 10 ? 1 : 2;
  return `${size.toFixed(digits)} ${units[index]}`;
}

function formatSpeed(value: number | undefined) {
  return `${formatBytes(value || 0)}/s`;
}

function formatNumber(value: number | undefined) {
  return (value || 0).toLocaleString('zh-CN');
}

function formatClock(iso?: string) {
  if (!iso) return '';
  const time = Date.parse(iso);
  if (!Number.isFinite(time)) return iso;
  const date = new Date(time);
  const pad = (part: number) => String(part).padStart(2, '0');
  return `${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}`;
}

function toneFor(percent: number) {
  if (percent >= 85) return 'danger';
  if (percent >= 70) return 'warn';
  return 'ok';
}

function Meter({ label, value, detail, percent, icon }: {
  label: string;
  value: string;
  detail?: string;
  percent?: number;
  icon?: React.ReactNode;
}) {
  const pct = Math.max(0, Math.min(100, percent ?? 0));
  return <div className="monitor-meter">
    <div className="monitor-meter__head">
      <span>{icon}{label}</span>
      <strong>{value}</strong>
    </div>
    {percent !== undefined && <div className="monitor-meter__track" role="progressbar" aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(pct)}>
      <span className="monitor-meter__fill" data-tone={toneFor(pct)} style={{ width: `${pct}%` }} />
    </div>}
    {detail && <small className="monitor-meter__detail">{detail}</small>}
  </div>;
}

function SandboxBlock({ sandbox }: { sandbox: MonitorSandbox }) {
  const items = [
    { label: '运行中', value: `${sandbox.running}`, tone: 'ok' },
    { label: '并发上限', value: `${sandbox.concurrencyLimit}`, tone: 'neutral' },
    { label: '已停止', value: `${sandbox.stopped}`, tone: 'neutral' },
    { label: '异常', value: `${sandbox.abnormal}`, tone: sandbox.abnormal > 0 ? 'danger' : 'neutral' },
  ];
  return <div className="monitor-sandbox">
    <div className="monitor-sandbox__head">
      <span><Box size={14} aria-hidden="true" />沙箱情况</span>
      <small>共 {sandbox.total} 个沙箱容器</small>
    </div>
    <div className="monitor-sandbox__stats">
      {items.map(item => <div key={item.label} className="monitor-sandbox__stat" data-tone={item.tone}>
        <strong>{item.value}</strong>
        <span>{item.label}</span>
      </div>)}
    </div>
    <div className="monitor-sandbox__resource">
      <span>沙箱总 CPU <strong>{sandbox.cpuPercent.toFixed(1)}%</strong></span>
      <span>沙箱总内存 <strong>{formatBytes(sandbox.memoryBytes)}</strong></span>
    </div>
  </div>;
}

function ServerCard({ server }: { server: MonitorServer }) {
  const snap: MonitorSnapshot | undefined = server.snapshot;
  return <article className="monitor-server">
    <header className="monitor-server__head">
      <div className="monitor-server__title">
        <span className="monitor-server__icon"><Server size={16} aria-hidden="true" /></span>
        <div>
          <strong>{server.name || server.id}</strong>
          <small>{snap?.hostname || `节点 ${server.id}`}</small>
        </div>
      </div>
      <span className={`monitor-status${server.online ? ' is-online' : ' is-offline'}`}>
        <i aria-hidden="true" />{server.online ? '在线' : '离线'}
      </span>
    </header>
    {!server.online || !snap ? <div className="monitor-server__offline">
      <WifiOff size={16} aria-hidden="true" />
      <span>{server.error || '采集器暂时无法连接'}</span>
    </div> : <>
      <div className="monitor-server__metrics">
        <Meter
          icon={<Cpu size={13} aria-hidden="true" />}
          label="CPU"
          value={`${snap.cpu.usagePercent.toFixed(1)}%`}
          detail={`${snap.cpu.cores} 核 · 1 分钟负载 ${snap.cpu.load1.toFixed(2)}`}
          percent={snap.cpu.usagePercent}
        />
        <Meter
          icon={<Activity size={13} aria-hidden="true" />}
          label="内存"
          value={`${snap.memory.usagePercent.toFixed(1)}%`}
          detail={`${formatBytes(snap.memory.used)} / ${formatBytes(snap.memory.total)}${snap.memory.swapTotal > 0 ? ` · Swap ${formatBytes(snap.memory.swapUsed)} / ${formatBytes(snap.memory.swapTotal)}` : ''}`}
          percent={snap.memory.usagePercent}
        />
        <Meter
          icon={<HardDrive size={13} aria-hidden="true" />}
          label="存储"
          value={`${snap.disk.usagePercent.toFixed(1)}%`}
          detail={`${formatBytes(snap.disk.used)} / ${formatBytes(snap.disk.total)} · 可用 ${formatBytes(snap.disk.available)}`}
          percent={snap.disk.usagePercent}
        />
        <div className="monitor-network">
          <div className="monitor-meter__head">
            <span><Network size={13} aria-hidden="true" />网络（{snap.network.interface || '默认网卡'}）</span>
            <strong>↓ {formatSpeed(snap.network.rxBytesPerSec)} · ↑ {formatSpeed(snap.network.txBytesPerSec)}</strong>
          </div>
          <div className="monitor-network__totals">
            <span>累计接收 <strong>{formatBytes(snap.network.rxTotal)}</strong></span>
            <span>累计发送 <strong>{formatBytes(snap.network.txTotal)}</strong></span>
          </div>
        </div>
      </div>
      <SandboxBlock sandbox={snap.sandbox} />
      <footer className="monitor-server__foot">采集时间：{formatClock(snap.collectedAt || server.updatedAt)}</footer>
    </>}
  </article>;
}

export default function AdminMonitorPanel({ currentEmail }: { currentEmail?: string }) {
  const [data, setData] = useState<MonitorPayload | null>(null);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState('');
  const seqRef = useRef(0);

  const load = useCallback(async (silent: boolean) => {
    const seq = ++seqRef.current;
    if (silent) setRefreshing(true);
    else setLoading(true);
    try {
      const payload = await api.adminMonitor();
      if (seq !== seqRef.current) return;
      setData(payload);
      setError('');
    } catch (cause) {
      if (seq !== seqRef.current) return;
      setError(cause instanceof Error ? cause.message : '监控数据读取失败');
    } finally {
      if (seq === seqRef.current) {
        setLoading(false);
        setRefreshing(false);
      }
    }
  }, []);

  useEffect(() => {
    void load(false);
    const timer = window.setInterval(() => {
      if (!document.hidden) void load(true);
    }, 5000);
    return () => window.clearInterval(timer);
  }, [load]);

  return <div className="admin-monitor">
    <div className="admin-monitor__top">
      <div>
        <h3><Activity size={17} aria-hidden="true" />服务器与用户用量监控</h3>
        <p>每 5 秒自动刷新{data?.collectedAt ? ` · 最近更新 ${formatClock(data.collectedAt)}` : ''}</p>
      </div>
      <button type="button" className="monitor-refresh" onClick={() => { void load(true); }} disabled={loading || refreshing}>
        {refreshing ? <Loader2 size={14} className="monitor-spin" aria-hidden="true" /> : <RefreshCw size={14} aria-hidden="true" />}
        {refreshing ? '刷新中' : '立即刷新'}
      </button>
    </div>
    {error && <p className="monitor-banner monitor-banner--error" role="alert">{error}</p>}
    {loading && !data ? <div className="monitor-loading"><Loader2 size={16} className="monitor-spin" aria-hidden="true" />正在读取服务器与用量数据…</div> : data ? <>
      {data.servers.length === 0 ? <p className="monitor-empty">尚未配置监控节点。</p> : <div className="monitor-server-grid">
        {data.servers.map(server => <ServerCard key={server.id} server={server} />)}
      </div>}

      <div className="monitor-summary">
        <span><Users size={14} aria-hidden="true" />用户总数 <strong>{formatNumber(data.summary?.userCount)}</strong></span>
        <span><Activity size={14} aria-hidden="true" />全站 Token 总用量 <strong>{formatNumber(data.summary?.totalTokens)}</strong></span>
        <span><ImageIcon size={14} aria-hidden="true" />全站图片生成量 <strong>{formatNumber(data.summary?.totalImages)}</strong></span>
      </div>

      <div className="monitor-rank-grid">
        <section className="monitor-rank">
          <header>
            <div>
              <h4><Activity size={15} aria-hidden="true" />用户 Token 总用量</h4>
              <p>按累计 Token 使用量降序排列</p>
            </div>
          </header>
          {data.tokenRanking.length === 0 ? <p className="monitor-empty">暂无用户用量数据。</p> : <div className="monitor-table-wrap">
            <table className="monitor-table">
              <thead><tr><th>排名</th><th>用户</th><th className="is-number">总 Token</th><th className="is-number">请求数</th></tr></thead>
              <tbody>
                {data.tokenRanking.map((item, index) => <tr key={item.userId}>
                  <td><span className={`monitor-rank-no${index < 3 ? ' is-top' : ''}`}>{index + 1}</span></td>
                  <td><span className="monitor-email" title={item.email}>{item.email}</span>{currentEmail && item.email === currentEmail ? <em className="monitor-me">我</em> : null}</td>
                  <td className="is-number">
                    <strong>{formatNumber(item.totalTokens)}</strong>
                    <small>输入 {formatNumber(item.promptTokens)} · 输出 {formatNumber(item.completionTokens)}</small>
                  </td>
                  <td className="is-number">{formatNumber(item.requests)}</td>
                </tr>)}
              </tbody>
            </table>
          </div>}
        </section>
        <section className="monitor-rank">
          <header>
            <div>
              <h4><ImageIcon size={15} aria-hidden="true" />用户图片生成量</h4>
              <p>按累计成功生成图片数量降序排列</p>
            </div>
          </header>
          {data.imageRanking.length === 0 ? <p className="monitor-empty">暂无用户生图数据。</p> : <div className="monitor-table-wrap">
            <table className="monitor-table">
              <thead><tr><th>排名</th><th>用户</th><th className="is-number">生成图片数</th></tr></thead>
              <tbody>
                {data.imageRanking.map((item, index) => <tr key={item.userId}>
                  <td><span className={`monitor-rank-no${index < 3 ? ' is-top' : ''}`}>{index + 1}</span></td>
                  <td><span className="monitor-email" title={item.email}>{item.email}</span>{currentEmail && item.email === currentEmail ? <em className="monitor-me">我</em> : null}</td>
                  <td className="is-number"><strong>{formatNumber(item.totalImages)}</strong></td>
                </tr>)}
              </tbody>
            </table>
          </div>}
        </section>
      </div>
    </> : null}
  </div>;
}
