/*
 *  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
 *
 *  Licensed under the Apache License, Version 2.0 (the "License");
 *  you may not use this file except in compliance with the License.
 *  You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 *  Unless required by applicable law or agreed to in writing, software
 *  distributed under the License is distributed on an "AS IS" BASIS,
 *  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 *  See the License for the specific language governing permissions and
 *  limitations under the License.
 */

import { Button, ButtonLoading } from '@/components/ui/button';
import { Card, CardContent, CardHeader } from '@/components/ui/card';
import api from '@/utils/api';
import request from '@/utils/next-request';
import { useState, useEffect, useCallback } from 'react';
import { useTranslation } from 'react-i18next';

type Slot = { template_id?: string; disabled?: boolean };
type Slots = Record<string, Slot>;
type Template = {
  id: string;
  name: string;
  kind: string;
  config?: { kind?: string };
};
const kinds = ['wiki', 'tree', 'page_index', 'graph', 'mind_map'] as const;
const matches = (a: Slots, b: Slots) =>
  kinds.every(
    (k) =>
      !!a[k]?.disabled === !!b[k]?.disabled &&
      (a[k]?.template_id || '') === (b[k]?.template_id || ''),
  );
function templateKind(item: Template) {
  const key = (item.config?.kind || item.kind || '').trim().toLowerCase();
  if (['knowledge_graph', 'knowledgegraph'].includes(key)) return 'graph';
  return key === 'mindmap' ? 'mind_map' : key;
}
async function templatesForTeam() {
  const all: Template[] = [];
  let received = 0;
  for (let page = 1; ; page++) {
    const { data: body } = await request.get(api.compilationTemplateGroups, {
      params: { page, page_size: 100 },
    });
    if (body?.code !== 0 || !Array.isArray(body.data?.groups))
      throw new Error('templates unavailable');
    const groups = body.data.groups as { templates?: Template[] }[];
    for (const g of groups) all.push(...(g.templates ?? []));
    received += groups.length;
    if (
      !groups.length ||
      received >= body.data.total ||
      body.data.total == null
    )
      break;
  }
  return all;
}

export function CompileDefaultsCard({
  tenantId,
  isOwner,
}: {
  tenantId: string;
  isOwner: boolean;
}) {
  return <TeamDefaults key={tenantId} tenantId={tenantId} isOwner={isOwner} />;
}

function TeamDefaults({
  tenantId,
  isOwner,
}: {
  tenantId: string;
  isOwner: boolean;
}) {
  const { t } = useTranslation();
  const tr = (key: string) => t('compileSetup.' + key);
  const endpoint =
    '/api/v1/tenants/' +
    encodeURIComponent(tenantId) +
    '/knowledge-compile-defaults';
  const [builtins, setBuiltins] = useState<Record<string, string>>({});
  const [slots, setSlots] = useState<Slots>({});
  const [saved, setSaved] = useState<Slots>({});
  const [templates, setTemplates] = useState<Template[] | null>(null);
  const [state, setState] = useState<'loading' | 'ready' | 'failed' | 'saving'>(
    'loading',
  );
  const [notice, setNotice] = useState('');
  const [reload, setReload] = useState(0);
  const [templateError, setTemplateError] = useState(false);
  const [templateReload, retryTemplates] = useState(0);
  const read = useCallback(async () => {
    const { data } = await request.get(endpoint);
    if (
      data?.code !== 0 ||
      data.data?.tenant_id !== tenantId ||
      !data.data?.defaults
    )
      throw new Error('unconfirmed');
    return {
      defaults: data.data.defaults as Slots,
      builtins: (data.data.builtins ?? {}) as Record<string, string>,
    };
  }, [endpoint, tenantId]);
  useEffect(() => {
    let active = true;
    read()
      .then(({ defaults: value, builtins }) => {
        if (active) {
          setBuiltins(builtins);
          setSlots(value);
          setSaved(value);
          setState('ready');
          setNotice('');
        }
      })
      .catch(() => {
        if (active) setState('failed');
      });
    return () => {
      active = false;
    };
  }, [read, reload]);
  useEffect(() => {
    let active = true;
    templatesForTeam()
      .then((rows) => {
        if (active) {
          setTemplates(rows);
          setTemplateError(false);
        }
      })
      .catch(() => {
        if (active) setTemplateError(true);
      });
    return () => {
      active = false;
    };
  }, [tenantId, templateReload]);
  const candidates = (kind: string): Template[] => {
    const rows = (templates ?? []).filter((x) => templateKind(x) === kind);
    const id = builtins[kind];
    return id
      ? [{ id, kind, name: tr('builtin') }, ...rows.filter((x) => x.id !== id)]
      : rows;
  };
  const automatic =
    matches(slots, saved) &&
    kinds.every((k) => !!builtins[k] && saved[k]?.template_id === builtins[k]);
  const missing = kinds.filter((k) => !slots[k] && candidates(k).length === 0);
  const recommendable = kinds.filter(
    (k) => !slots[k] && (!!builtins[k] || candidates(k).length === 1),
  );
  const adopt = () => {
    const updated = { ...slots };
    for (const key of recommendable)
      updated[key] = { template_id: candidates(key)[0].id };
    setSlots(updated);
    setNotice('');
  };
  const save = async () => {
    if (!isOwner || state !== 'ready') return;
    setNotice('');
    setState('saving');
    let submitted = false;
    try {
      const defaults: Slots = {};
      for (const [key, value] of Object.entries(slots)) {
        if (value.disabled) defaults[key] = { disabled: true };
        else if (value.template_id)
          defaults[key] = { template_id: value.template_id };
      }
      const { data: body } = await request.put(endpoint, { defaults });
      if (body?.code !== 0) {
        setNotice('saveFailed');
        return;
      }
      submitted = true;
      const { defaults: current, builtins } = await read();
      setBuiltins(builtins);
      if (!matches(defaults, current)) {
        setNotice('unverified');
        return;
      }
      setSaved(current);
      setSlots(current);
      setNotice(body.data?.recovery_pending ? 'pending' : 'confirmed');
    } catch {
      setNotice(submitted ? 'unverified' : 'uncertain');
    } finally {
      setState('ready');
    }
  };
  const busy = state === 'saving';
  return (
    <Card className="mt-4" data-testid="compile-defaults-card">
      <CardHeader className="gap-1">
        <h3 className="font-medium text-text-primary">{tr('title')}</h3>
        <p className="text-sm text-text-secondary">
          {tr(automatic ? 'automatic' : isOwner ? 'owner' : 'member')}
        </p>
      </CardHeader>
      <CardContent className="space-y-3 text-sm">
        {state === 'loading' ? (
          <p role="status">{tr('loading')}</p>
        ) : state === 'failed' ? (
          <p role="alert">
            {tr('readFailed')}{' '}
            <button
              type="button"
              className="underline"
              onClick={() => {
                setState('loading');
                setReload((n) => n + 1);
              }}
            >
              {t('knowledgeCompilation.retryQuery')}
            </button>
          </p>
        ) : (
          <>
            {templateError && (
              <p role="alert">
                {tr('templateFailed')}{' '}
                <button
                  type="button"
                  className="underline"
                  onClick={() => retryTemplates((n) => n + 1)}
                >
                  {t('knowledgeCompilation.retryQuery')}
                </button>
              </p>
            )}
            {kinds.map((key) => {
              const slot = slots[key],
                options = candidates(key);
              const id = slot?.template_id;
              const current = options.find((o) => o.id === id);
              return (
                <label key={key} className="flex flex-wrap items-center gap-2">
                  <span className="w-36">{tr(key)}</span>
                  {isOwner ? (
                    <select
                      className="h-9 min-w-0 max-w-full w-72 rounded-md border border-border-default bg-bg-base px-2 text-text-primary [color-scheme:light] dark:[color-scheme:dark]"
                      data-testid={'compile-defaults-' + key}
                      disabled={
                        busy ||
                        ((!templates || templateError) && !builtins[key])
                      }
                      value={slot?.disabled ? 'off' : id || ''}
                      onChange={(e) => {
                        const value = e.target.value,
                          next = { ...slots };
                        if (!value) delete next[key];
                        else
                          next[key] =
                            value === 'off'
                              ? { disabled: true }
                              : { template_id: value };
                        setSlots(next);
                        setNotice('');
                      }}
                    >
                      {(!builtins[key] || !slot) && (
                        <option value="">{tr('unset')}</option>
                      )}
                      <option value="off">{tr('off')}</option>
                      {id && !current && (
                        <option value={id} disabled>
                          {tr('unavailable')}
                        </option>
                      )}
                      {options.map((o) => (
                        <option key={o.id} value={o.id}>
                          {o.name}
                        </option>
                      ))}
                    </select>
                  ) : (
                    <span className="text-text-secondary">
                      {slot?.disabled
                        ? tr('off')
                        : id
                          ? current?.name || tr('enabled')
                          : tr('unset')}
                    </span>
                  )}
                </label>
              );
            })}
            {isOwner && (
              <>
                <div className="flex flex-wrap gap-2">
                  {recommendable.length > 0 && (
                    <Button
                      size="sm"
                      variant="secondary"
                      data-testid="compile-defaults-adopt"
                      disabled={
                        busy || (templateError && !Object.keys(builtins).length)
                      }
                      onClick={adopt}
                    >
                      {tr(Object.keys(builtins).length ? 'fill' : 'recommend')}
                    </Button>
                  )}
                  <ButtonLoading
                    data-testid="compile-defaults-save"
                    size="sm"
                    loading={busy}
                    disabled={
                      busy ||
                      (templateError && !Object.keys(builtins).length) ||
                      !Object.keys(slots).length ||
                      (matches(slots, saved) && notice !== 'pending')
                    }
                    onClick={save}
                  >
                    {tr('save')}
                  </ButtonLoading>
                </div>
                {!Object.keys(slots).length &&
                  Object.keys(saved).length > 0 && <p>{tr('disableHint')}</p>}
                {templates && !templateError && missing.length > 0 && (
                  <p className="text-text-secondary">
                    {tr('missing')} {missing.map((k) => tr(k)).join(' / ')}
                  </p>
                )}
                {notice && (
                  <p
                    role="status"
                    className={
                      notice === 'confirmed'
                        ? 'text-state-success'
                        : 'text-state-warning'
                    }
                  >
                    {tr(notice)}
                  </p>
                )}
              </>
            )}
          </>
        )}
      </CardContent>
    </Card>
  );
}
export default CompileDefaultsCard;
