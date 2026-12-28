import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import request from '@/utils/next-request';
import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';

const empty = { theme: '', fonts: '', primary: '', accent: '' };
type Style = typeof empty;
const choices = {
  theme: ['', 'navy', 'fresh', 'dark'],
  fonts: ['', 'sans', 'serif'],
};
const color = /^#[0-9a-f]{6}$/i;

function readStyle(
  body: { code?: number; data?: Style & { tenant_id: string } },
  id: string,
): Style {
  const row = body?.data;
  if (
    body?.code !== 0 ||
    row?.tenant_id !== id ||
    !choices.theme.includes(row.theme) ||
    !choices.fonts.includes(row.fonts) ||
    !(
      (row.primary === '' && row.accent === '') ||
      (color.test(row.primary) && color.test(row.accent))
    )
  ) {
    throw new Error('Invalid team style response');
  }
  const { theme, fonts, primary, accent } = row;
  return { theme, fonts, primary, accent };
}

export function DocumentDesignCard({ tenantId }: { tenantId: string }) {
  const { t } = useTranslation();
  const tr = (key: string) => t('documentDesign.' + key);
  const [opened, setOpened] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const [status, setStatus] = useState<
    'loading' | 'loadFailed' | 'ready' | 'saving' | 'saved' | 'saveFailed'
  >('loading');
  const [draft, setDraft] = useState<Style>(empty);
  const endpoint =
    '/api/v1/tenants/' + encodeURIComponent(tenantId) + '/document-design';
  useEffect(() => {
    if (!opened) return;
    let active = true;
    request
      .get(endpoint)
      .then(({ data }) => {
        if (!active) return;
        setDraft(readStyle(data, tenantId));
        setStatus('ready');
      })
      .catch(() => {
        if (active) setStatus('loadFailed');
      });
    return () => {
      active = false;
    };
  }, [attempt, endpoint, tenantId, opened]);
  const edit = (patch: Partial<Style>) => {
    setStatus('ready');
    setDraft({ ...draft, ...patch });
  };
  const same =
    !!draft.primary &&
    draft.primary.toLowerCase() === draft.accent.toLowerCase();
  const save = async () => {
    if (same || status === 'saving') return;
    setStatus('saving');
    try {
      const { data } = await request.put(endpoint, draft);
      const confirmed = readStyle(data, tenantId);
      if (
        Object.keys(empty).some(
          (k) => confirmed[k as keyof Style] !== draft[k as keyof Style],
        )
      )
        throw new Error('Team style not confirmed');
      setStatus('saved');
    } catch {
      setStatus('saveFailed');
    }
  };
  return (
    <Card className="min-w-0 p-5">
      <details
        onToggle={(e) => {
          if (e.currentTarget.open) setOpened(true);
        }}
      >
        <summary className="cursor-pointer font-medium">{tr('title')}</summary>
        <p className="my-3 text-sm text-text-secondary">{tr('hint')}</p>
        {status === 'loading' ? (
          <p role="status">{tr(status)}</p>
        ) : status === 'loadFailed' ? (
          <div role="alert">
            {tr(status)}{' '}
            <Button
              variant="outline"
              onClick={() => {
                setStatus('loading');
                setAttempt(attempt + 1);
              }}
            >
              {tr('retry')}
            </Button>
          </div>
        ) : (
          <fieldset
            disabled={status === 'saving'}
            className="flex min-w-0 flex-wrap items-end gap-4"
          >
            {(['theme', 'fonts'] as const).map((k) => (
              <label key={k} className="grid min-w-0 gap-1">
                {tr(k)}
                <select
                  className="rounded-md border bg-bg-base p-2 text-text-primary"
                  value={draft[k]}
                  onChange={(e) => edit({ [k]: e.target.value })}
                >
                  {choices[k].map((v) => (
                    <option key={v} value={v}>
                      {tr(v || 'auto')}
                    </option>
                  ))}
                </select>
              </label>
            ))}
            <label className="flex items-center gap-2 py-2">
              <input
                type="checkbox"
                checked={!!draft.primary}
                onChange={(e) =>
                  edit(
                    e.target.checked
                      ? { primary: '#1d4ed8', accent: '#0f766e' }
                      : { primary: '', accent: '' },
                  )
                }
              />
              {tr('brand')}
            </label>
            {draft.primary &&
              (['primary', 'accent'] as const).map((k) => (
                <label key={k} className="grid gap-1">
                  {tr(k)}
                  <input
                    type="color"
                    className="h-9 w-16 cursor-pointer"
                    value={draft[k]}
                    onChange={(e) => edit({ [k]: e.target.value })}
                  />
                  <span className="font-mono text-xs">{draft[k]}</span>
                </label>
              ))}
            <div className="flex w-full flex-wrap items-center gap-2">
              <Button
                type="button"
                disabled={same || status === 'saving'}
                onClick={save}
              >
                {tr('save')}
              </Button>
              <Button
                type="button"
                variant="outline"
                onClick={() => edit(empty)}
              >
                {tr('reset')}
              </Button>
              {same && <span role="alert">{tr('same')}</span>}
              {status === 'saveFailed' && (
                <span role="alert">{tr(status)}</span>
              )}
              {status === 'saved' && <span role="status">{tr(status)}</span>}
            </div>
          </fieldset>
        )}
      </details>
    </Card>
  );
}
