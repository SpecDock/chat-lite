import { useId, useLayoutEffect, useRef, useState } from 'react';
import { useGSAP } from '@gsap/react';
import { gsap } from 'gsap';
import type { ContextUsage } from '../../shared/types';
import type { ContextUsageState } from './useContextUsage';
import './context-usage.css';

gsap.registerPlugin(useGSAP);

const categories = [
  ['messages', '消息'],
  ['tools', '工具'],
  ['memory', '记忆'],
  ['skills', '技能'],
  ['system', '系统提示词'],
  ['other', '其他'],
] as const;

const tokens = new Intl.NumberFormat('zh-CN');
const percent = new Intl.NumberFormat('zh-CN', { style: 'percent', maximumFractionDigits: 1 });
const formatPercent = (ratio: number) => ratio > 0 && ratio < 0.001 ? '<0.1%' : percent.format(ratio);
const usageRatio = ({ promptTokens, tokenLimit }: ContextUsage) => promptTokens / tokenLimit;
const clampPercent = (ratio: number) => Math.max(0, Math.min(100, ratio * 100));

function UsageDetails({ usage }: { usage: ContextUsage }) {
  const ratio = usageRatio(usage);
  const weights = categories.reduce((sum, [key]) => sum + usage.breakdown[key], 0);
  const cacheRate = usage.cachedTokens !== null && usage.promptTokens > 0
    ? formatPercent(usage.cachedTokens / usage.promptTokens)
    : null;

  return <>
    <div className="context-usage-panel__numbers">
      <span>{usage.estimated ? '估算输入 / 应用预算' : '输入 / 应用预算'}</span>
      <span>{tokens.format(usage.promptTokens)} / {tokens.format(usage.tokenLimit)}</span>
    </div>
    <div className="context-usage-panel__track" role="progressbar" aria-label="应用上下文预算占用"
      aria-valuenow={clampPercent(ratio)} aria-valuetext={`${usage.estimated ? '约 ' : ''}${formatPercent(ratio)}`}>
      <div className="context-usage-panel__fill" style={{ width: `${clampPercent(ratio)}%` }} />
    </div>
    <div className="context-usage-panel__breakdown">
      <p>分项占比（估算）</p>
      <dl>
        {categories.map(([key, label]) => <div key={key}>
          <dt>{label}</dt>
          <dd>{weights > 0 ? formatPercent(usage.breakdown[key] / weights) : '—'}</dd>
        </div>)}
      </dl>
    </div>
    <dl className="context-usage-panel__cache">
      <dt>缓存命中率</dt>
      <dd className={cacheRate === null ? undefined : 'is-available'}>{cacheRate ?? '未提供'}</dd>
    </dl>
  </>;
}

export default function ContextUsageIndicator({ usage }: { usage: ContextUsageState }) {
  const [open, setOpen] = useState(false);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const positionRef = useRef<HTMLDivElement>(null);
  const panelRef = useRef<HTMLElement>(null);
  const panelId = useId();
  const titleId = `${panelId}-title`;
  const snapshot = typeof usage === 'object' ? usage : null;
  const ratio = snapshot ? usageRatio(snapshot) : null;
  const status = usage === 'loading' ? '正在读取…' : usage === 'unavailable' ? '暂时无法读取' : '暂无数据';
  const summary = ratio === null ? status : `${snapshot?.estimated ? '约 ' : ''}${formatPercent(ratio)}`;
  const buttonLabel = `上下文窗口：${summary}`;

  useLayoutEffect(() => {
    if (!open) return;
    const trigger = triggerRef.current;
    const position = positionRef.current;
    const panel = panelRef.current;
    if (!trigger || !position || !panel) return;
    const composer = trigger.closest('.chat-composer');
    const viewport = window.visualViewport;
    const place = () => {
      const margin = 8;
      const { right, top } = trigger.getBoundingClientRect();
      const leftEdge = (viewport?.offsetLeft ?? 0) + margin;
      const topEdge = (viewport?.offsetTop ?? 0) + margin;
      const rightEdge = (viewport?.offsetLeft ?? 0) + (viewport?.width ?? window.innerWidth) - margin;
      const width = Math.min(276, Math.max(0, rightEdge - leftEdge));
      // Stay above the composer without obscuring the input; in short viewports keep the trigger clear and let the card scroll.
      const composerTop = composer?.getBoundingClientRect().top ?? top;
      const anchor = composerTop - topEdge >= 120 ? composerTop : top;
      position.style.left = `${Math.max(leftEdge, Math.min(right - width, rightEdge - width))}px`;
      position.style.bottom = `${window.innerHeight - anchor + margin}px`;
      position.style.width = `${width}px`;
      panel.style.maxHeight = `${Math.max(0, anchor - topEdge - margin)}px`;
    };
    const dismissOutside = (event: Event) => {
      if (event.target instanceof Node && !trigger.contains(event.target) && !position.contains(event.target)) setOpen(false);
    };
    const dismissOnEscape = (event: KeyboardEvent) => {
      if (event.key !== 'Escape' || event.defaultPrevented) return;
      event.preventDefault();
      setOpen(false);
      trigger.focus({ preventScroll: true });
    };

    place();
    const observer = typeof ResizeObserver !== 'undefined' ? new ResizeObserver(place) : null;
    observer?.observe(trigger);
    if (composer) observer?.observe(composer);
    window.addEventListener('resize', place);
    window.addEventListener('scroll', place, true);
    viewport?.addEventListener('resize', place);
    viewport?.addEventListener('scroll', place);
    document.addEventListener('pointerdown', dismissOutside);
    document.addEventListener('focusin', dismissOutside);
    document.addEventListener('keydown', dismissOnEscape);
    return () => {
      observer?.disconnect();
      window.removeEventListener('resize', place);
      window.removeEventListener('scroll', place, true);
      viewport?.removeEventListener('resize', place);
      viewport?.removeEventListener('scroll', place);
      document.removeEventListener('pointerdown', dismissOutside);
      document.removeEventListener('focusin', dismissOutside);
      document.removeEventListener('keydown', dismissOnEscape);
    };
  }, [open]);

  useGSAP(() => {
    if (!open || !panelRef.current || window.matchMedia('(prefers-reduced-motion: reduce)').matches) return;
    gsap.fromTo(panelRef.current, { opacity: 0, y: 3 }, { opacity: 1, y: 0, duration: 0.18, ease: 'power2.out' });
  }, { scope: positionRef, dependencies: [open], revertOnUpdate: true });

  return <>
    <button ref={triggerRef} type="button" className="context-usage-trigger" aria-label={buttonLabel}
      title={buttonLabel} aria-expanded={open} aria-controls={open ? panelId : undefined} onClick={() => setOpen(value => !value)}>
      <svg width="20" height="20" viewBox="0 0 20 20" fill="none" aria-hidden="true">
        <circle className="context-usage-trigger__track" cx="10" cy="10" r="7" strokeWidth="2"
          strokeDasharray={ratio === null ? '2 2.4' : undefined} />
        {ratio !== null && ratio > 0 && <circle cx="10" cy="10" r="7" stroke="currentColor" strokeWidth="2"
          pathLength="100" strokeDasharray={`${clampPercent(ratio)} 100`} strokeLinecap="round" transform="rotate(-90 10 10)" />}
      </svg>
    </button>
    {open && <div ref={positionRef} className="context-usage-position">
      <section ref={panelRef} id={panelId} aria-labelledby={titleId} className="context-usage-panel" tabIndex={0}>
        <header className="context-usage-panel__header">
          <h2 id={titleId}>上下文窗口</h2>
          {snapshot && <strong>{summary}</strong>}
        </header>
        <p className="context-usage-panel__caption">最近一次主模型请求</p>
        {snapshot ? <UsageDetails usage={snapshot} /> : <p className="context-usage-panel__empty">{status}</p>}
      </section>
    </div>}
  </>;
}
