import { useCallback, useEffect, useRef, useState } from 'react';
import { api } from '../../shared/api/client';
import type { ContextUsage } from '../../shared/types';

export type ContextUsageState = ContextUsage | null | 'loading' | 'unavailable';
type UsageEntry = Exclude<ContextUsageState, 'loading'>;

function compareCapturedAt(a: string, b: string) {
  // Date.parse truncates RFC3339Nano to milliseconds. Compare the remaining digits on a tie.
  const nanos = (value: string) => Number((value.match(/\.(\d+)/)?.[1] ?? '').padEnd(9, '0').slice(3));
  return Date.parse(a) - Date.parse(b) || nanos(a) - nanos(b);
}

export function useContextUsage(conversationId?: string) {
  const [entries, setEntries] = useState<Partial<Record<string, UsageEntry>>>({});
  const requestRef = useRef<{ id: string; controller: AbortController } | null>(null);

  const setSnapshot = useCallback((id: string, next: UsageEntry, streamed = false) => {
    setEntries(entries => {
      const previous = entries[id];
      if (previous && previous !== 'unavailable') {
        if (!next || next === 'unavailable') return entries;
        const order = compareCapturedAt(next.capturedAt, previous.capturedAt);
        if (order < 0 || (!streamed && order === 0)) return entries;
      } else if (previous === null && next === 'unavailable') {
        return entries;
      }
      return previous === next ? entries : { ...entries, [id]: next };
    });
  }, []);

  const refresh = useCallback(async (id: string) => {
    requestRef.current?.controller.abort();
    const request = { id, controller: new AbortController() };
    requestRef.current = request;
    try {
      const { contextUsage } = await api.contextUsage(id, request.controller.signal);
      if (requestRef.current === request) setSnapshot(id, contextUsage ?? null);
    } catch {
      if (requestRef.current === request) setSnapshot(id, 'unavailable');
    } finally {
      if (requestRef.current === request) requestRef.current = null;
    }
  }, [setSnapshot]);

  const acceptStream = useCallback((id: string, usage: ContextUsage) => setSnapshot(id, usage, true), [setSnapshot]);

  const forget = useCallback((id: string) => {
    if (requestRef.current?.id === id) {
      requestRef.current.controller.abort();
      requestRef.current = null;
    }
    setEntries(entries => {
      if (!(id in entries)) return entries;
      const next = { ...entries };
      delete next[id];
      return next;
    });
  }, []);

  useEffect(() => {
    if (conversationId) void refresh(conversationId);
    return () => {
      requestRef.current?.controller.abort();
      requestRef.current = null;
    };
  }, [conversationId, refresh]);

  const entry = conversationId ? entries[conversationId] : null;
  const usage: ContextUsageState = entry === undefined ? 'loading' : entry;
  return { usage, refresh, acceptStream, forget };
}
