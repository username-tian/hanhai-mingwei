import { ChangeEvent, FormEvent, useEffect, useRef, useState } from 'react';
import { Check, Layers3, Pencil, Plus, X } from 'lucide-react';
import { useTranslation } from 'react-i18next';

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';

import { TruncatedText } from '@/components/truncated-text';
import { Button } from '@/components/ui/button';
import { AdminPageFrame } from './components/admin-page-frame';
import { Input } from '@/components/ui/input';
import {
  teamModelApi,
  selectTeamChatModel,
  getAdminModelScope,
  listAdminCustomModels,
  saveAdminCustomModel,
} from '@/services/admin-service';

type CustomModel = {
  id: string;
  model_name: string;
  /** 'chat' or 'embedding'; absent from an older answer. */
  model_type?: string;
  base_url: string;
  has_api_key: boolean;
  editable: boolean;
  verified?: boolean;
  is_default?: boolean;
};

type ModelDraft = {
  base_url: string;
  api_key?: string;
  model_name: string;
};

const queryRoot = ['admin', 'model-configuration'];
const failureKind = (error: unknown) =>
  error && typeof error === 'object' && 'kind' in error ? error.kind : null;
const failureResult = (error: unknown) =>
  error && typeof error === 'object' && 'result' in error ? error.result : null;
const loadErrorKey = (error: unknown) =>
  failureKind(error) === 'forbidden' ? 'scopeError' : 'loadError';
// Only results listed here reach the page; any other value falls back to the generic message.
const saveResultMessages: Record<string, string> = {
  invalid: 'saveInvalid',
  conflict: 'saveConflict',
  unreachable: 'saveUnreachable',
};
const saveErrorKey = (error: unknown) => {
  switch (failureKind(error)) {
    case 'invalid-url':
      return 'serviceAddressInvalid';
    case 'invalid-model':
      return 'invalidModel';
    case 'key-required':
      return 'apiKeyRequired';
    case 'invalid-key':
      return 'invalidKey';
    case 'model-not-found':
      return 'modelNotFound';
    case 'rate-limited':
      return 'rateLimited';
    case 'connection-failed':
      return 'saveUnreachable';
    case 'invalid-reply':
      return 'invalidReply';
    case 'timeout':
      return 'probeTimeout';
    case 'model-conflict':
      return 'saveConflict';
    case 'not-editable':
    case 'save-failed':
      return 'saveFailed';
    case 'forbidden':
      return 'scopeError';
    case 'stale-workspace':
      return 'workspaceChanged';
    case 'network':
      return 'saveNetworkError';
  }
  const result = failureResult(error);
  return (
    (typeof result === 'string' && saveResultMessages[result]) || 'saveError'
  );
};
const isHttpUrl = (value: string) => {
  try {
    const { protocol } = new URL(value);
    return protocol === 'http:' || protocol === 'https:';
  } catch {
    return false;
  }
};

function useModelScope(team: boolean) {
  return useQuery({
    queryKey: [...queryRoot, team ? 'team-scope' : 'scope'],
    queryFn: team ? teamModelApi.scope : getAdminModelScope,
    retry: false,
    staleTime: 0,
    gcTime: 0,
    refetchOnWindowFocus: false,
  });
}

export default function AdminModelConfiguration({
  team = false,
}: {
  team?: boolean;
}) {
  const scope = useModelScope(team);
  const workspace = scope.isSuccess && !scope.isFetching ? scope.data.id : '';
  return (
    <WorkspaceModelConfiguration
      key={workspace}
      team={team}
      workspace={workspace}
      scope={scope}
    />
  );
}

function WorkspaceModelConfiguration({
  team,
  workspace,
  scope,
}: {
  workspace: string;
  scope: ReturnType<typeof useModelScope>;
  team: boolean;
}) {
  const { t } = useTranslation();
  const tr = (key: string) => t('admin.modelConfiguration.' + key);
  const client = useQueryClient();
  const [dialogModel, setDialogModel] = useState<CustomModel | 'new' | null>(
    null,
  );
  const [saved, setSaved] = useState(false);

  const models = useQuery({
    queryKey: [...queryRoot, workspace, 'custom-models', team],
    queryFn: () => (team ? teamModelApi.list() : listAdminCustomModels()),
    enabled: !!workspace,
    retry: false,
  });

  const refreshModels = () =>
    Promise.all([
      client.invalidateQueries({
        queryKey: [...queryRoot, workspace, 'custom-models'],
      }),
      ...[
        'allModels',
        'listDefaultModels',
        'addedProviders',
        'tenantInfo',
        'fetchBuiltinHomeAgent',
        'fetchAgentDetail',
      ].map((key) => client.invalidateQueries({ queryKey: [key] })),
    ]);
  const selectDefault = useMutation({
    mutationFn: (id: string) => selectTeamChatModel(workspace, id, team),
    onSuccess: refreshModels,
  });

  // A failed refetch leaves the previous rows in React Query. Never offer
  // those rows as the source of another write after a save or default change.
  const refreshing = models.isFetching || selectDefault.isPending;

  const openDialog = (model: CustomModel | 'new') => {
    selectDefault.reset();
    setSaved(false);
    setDialogModel(model);
  };

  return (
    <AdminPageFrame title={tr('title')} description={tr('description')}>
      <div className="max-w-3xl space-y-4">
        {scope.isPending && <p role="status">{tr('loading')}</p>}
        {scope.isError && <p role="alert">{tr(loadErrorKey(scope.error))}</p>}
        {workspace && (
          <>
            <div className="inline-flex max-w-full items-center gap-2 rounded-md border border-border-button bg-bg-card px-3 py-2 text-sm">
              <Layers3
                aria-hidden="true"
                className="size-4 shrink-0 text-text-secondary"
              />
              <span className="shrink-0 text-text-secondary">
                {tr('workspace')}
              </span>
              <TruncatedText
                as="span"
                className="min-w-0 truncate font-medium text-text-primary"
                tooltip={scope.data?.name || workspace}
              >
                {scope.data?.name || workspace}
              </TruncatedText>
            </div>
            <section className="space-y-3">
              <header className="flex flex-wrap items-center justify-between gap-3">
                <h2 className="text-base font-semibold text-text-primary">
                  {tr('listTitle')}
                </h2>
                <Button
                  variant="accent"
                  disabled={
                    selectDefault.isPending ||
                    (!!models.data && (models.isError || models.isFetching))
                  }
                  onClick={() => openDialog('new')}
                >
                  <Plus aria-hidden="true" />
                  {tr('addButton')}
                </Button>
              </header>
              {selectDefault.isError && (
                <p role="alert">{tr('defaultFailed')}</p>
              )}
              {saved && (
                <p role="status" className="text-sm text-text-secondary">
                  {tr('saved')}
                </p>
              )}
              {models.isFetching && <p role="status">{tr('loading')}</p>}
              {models.isError && (
                <p role="alert">{tr(loadErrorKey(models.error))}</p>
              )}
              {models.isSuccess && models.data.length === 0 && (
                <p role="status" className="text-sm text-text-secondary">
                  {tr('empty')}
                </p>
              )}
              {models.isSuccess && models.data.length > 0 && (
                <ul className="space-y-2">
                  {models.data.map((item) => (
                    <li
                      key={item.id}
                      className="flex flex-col gap-3 rounded-lg border border-border-button bg-bg-card px-4 py-3 sm:flex-row sm:items-center sm:justify-between"
                    >
                      <div className="min-w-0 flex-1 space-y-1">
                        <TruncatedText
                          as="span"
                          className="block max-w-full truncate font-medium text-text-primary"
                          tooltip={item.model_name}
                        >
                          {item.model_name}
                        </TruncatedText>
                        <p className="break-all text-sm text-text-secondary">
                          {item.base_url}
                        </p>
                        <p className="text-xs text-text-secondary">
                          {item.model_type &&
                            tr(
                              item.model_type === 'embedding'
                                ? 'kindEmbedding'
                                : 'kindChat',
                            ) + ' · '}
                          {tr(item.has_api_key ? 'keyStored' : 'keyMissing')}
                        </p>
                      </div>
                      {item.is_default ? (
                        <span className="text-sm text-text-primary">
                          {tr('teamDefault')}
                        </span>
                      ) : item.editable && item.verified ? (
                        <Button
                          variant="secondary"
                          disabled={refreshing}
                          onClick={() => {
                            setSaved(false);
                            selectDefault.mutate(item.id);
                          }}
                        >
                          {tr('makeDefault')}
                        </Button>
                      ) : null}
                      {item.editable ? (
                        <Button
                          variant="secondary"
                          className="shrink-0"
                          disabled={refreshing}
                          aria-label={`${tr('edit')} ${item.model_name}`}
                          onClick={() => openDialog(item)}
                        >
                          <Pencil aria-hidden="true" />
                          {tr('edit')}
                        </Button>
                      ) : (
                        <span className="shrink-0 text-sm text-text-secondary">
                          {tr('notEditable')}
                        </span>
                      )}
                    </li>
                  ))}
                </ul>
              )}
            </section>
          </>
        )}
      </div>
      {dialogModel && (
        <ModelDialog
          key={dialogModel === 'new' ? 'new' : dialogModel.id}
          workspace={workspace}
          team={team}
          model={dialogModel === 'new' ? null : dialogModel}
          onClose={() => setDialogModel(null)}
          onSaved={() => {
            setDialogModel(null);
            setSaved(true);
            void refreshModels();
          }}
        />
      )}
    </AdminPageFrame>
  );
}

function ModelDialog({
  team,
  workspace,
  model,
  onClose,
  onSaved,
}: {
  workspace: string;
  model: CustomModel | null;
  team: boolean;
  onClose: () => void;
  onSaved: () => void;
}) {
  const { t } = useTranslation();
  const tr = (key: string) => t('admin.modelConfiguration.' + key);
  const originalUrl = model?.base_url ?? '';
  const [serviceAddress, setServiceAddress] = useState(originalUrl);
  const [apiKey, setApiKey] = useState('');
  const [modelName, setModelName] = useState(model?.model_name ?? '');
  const [attempted, setAttempted] = useState(false);
  const [touched, setTouched] = useState({
    address: false,
    key: false,
    name: false,
  });
  const markTouched = (field: keyof typeof touched) => {
    setTouched((previous) => ({ ...previous, [field]: true }));
  };
  // isPending only updates after a render, so this also blocks same-tick resubmits
  const submitting = useRef(false);

  const save = useMutation({
    mutationFn: (draft: ModelDraft) =>
      (team ? teamModelApi.save : saveAdminCustomModel)(
        workspace,
        model?.id ?? null,
        draft,
      ),
    onSuccess: onSaved,
  });
  const busy = save.isPending;

  useEffect(() => {
    if (busy) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [busy, onClose]);

  const addressValue = serviceAddress.trim();
  const nameValue = modelName.trim();
  const keyValue = apiKey.trim();
  // A stored key only belongs to the address it was saved with
  const addressChanged = !!model && addressValue !== originalUrl.trim();
  const keyRequired = !model?.has_api_key || addressChanged;

  const addressError = !addressValue
    ? (attempted || touched.address) && 'serviceAddressRequired'
    : isHttpUrl(addressValue)
      ? ''
      : 'serviceAddressInvalid';
  const nameError =
    (attempted || touched.name) && !nameValue ? 'modelNameRequired' : '';
  const keyError = !keyValue
    ? keyRequired && (attempted || touched.key || addressChanged)
      ? addressChanged
        ? 'endpointChangedKey'
        : 'apiKeyRequired'
      : ''
    : '';
  const valid =
    !!addressValue &&
    !addressError &&
    !!nameValue &&
    !nameError &&
    (!keyRequired || !!keyValue);

  const changeAddress = (event: ChangeEvent<HTMLInputElement>) => {
    const next = event.target.value;
    if (next.trim() !== serviceAddress.trim() && apiKey) setApiKey('');
    setServiceAddress(next);
  };

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    setAttempted(true);
    if (submitting.current || !valid) return;
    submitting.current = true;
    save.mutate(
      {
        base_url: addressValue,
        model_name: nameValue,
        ...(keyValue ? { api_key: keyValue } : {}),
      },
      { onSettled: () => (submitting.current = false) },
    );
  };

  return (
    <div className="fixed inset-0 z-50 overflow-y-auto bg-black/50">
      <div className="flex min-h-full items-center justify-center p-4">
        {/* The panel sits on the overlay, so it takes the base colour: the card
            colour is a translucent tint for cards on a page, and over the
            overlay it let the model list show through the form. */}
        <form
          role="dialog"
          aria-modal="true"
          aria-labelledby="admin-model-dialog-title"
          onSubmit={submit}
          onChange={() => {
            if (
              save.isError &&
              failureKind(save.error) !== 'forbidden' &&
              failureKind(save.error) !== 'stale-workspace' &&
              failureKind(save.error) !== 'model-conflict'
            ) {
              save.reset();
            }
          }}
          className="w-full max-w-lg space-y-5 rounded-xl border border-border-button bg-bg-base p-5 shadow-lg sm:p-6"
        >
          <header className="flex items-start justify-between gap-3">
            <div className="space-y-1">
              <h2
                id="admin-model-dialog-title"
                className="text-base font-semibold text-text-primary"
              >
                {tr(model ? 'editTitle' : 'addTitle')}
              </h2>
              <p className="text-sm text-text-secondary">
                {tr('dialogDescription')}
              </p>
            </div>
            <Button
              type="button"
              variant="static"
              size="auto"
              aria-label={tr('close')}
              disabled={busy}
              onClick={onClose}
              className="shrink-0 text-text-secondary disabled:opacity-50"
            >
              <X aria-hidden="true" className="size-4" />
            </Button>
          </header>
          <div className="space-y-2">
            <label
              className="block text-sm font-medium"
              htmlFor="model-service-address"
            >
              {tr('serviceAddress')}
            </label>
            <Input
              id="model-service-address"
              type="url"
              value={serviceAddress}
              autoFocus
              disabled={busy}
              aria-invalid={!!addressError}
              aria-describedby="model-service-address-message"
              onBlur={() => markTouched('address')}
              onChange={changeAddress}
            />
            <p
              id="model-service-address-message"
              role={addressError ? 'alert' : undefined}
              className={`text-xs ${addressError ? 'text-state-error' : 'text-text-secondary'}`}
            >
              {tr(addressError || 'serviceAddressHelp')}
            </p>
          </div>
          <div className="space-y-2">
            <label className="block text-sm font-medium" htmlFor="model-key">
              {tr('apiKey')}
            </label>
            <Input
              id="model-key"
              type="password"
              autoComplete="new-password"
              value={apiKey}
              disabled={busy}
              aria-invalid={!!keyError}
              aria-describedby="model-key-message"
              onBlur={() => markTouched('key')}
              onChange={(event) => setApiKey(event.target.value)}
            />
            <p
              id="model-key-message"
              role={keyError ? 'alert' : undefined}
              className={`text-xs ${keyError ? 'text-state-error' : 'text-text-secondary'}`}
            >
              {tr(keyError || (keyRequired ? 'apiKeyHelp' : 'apiKeyKeepHelp'))}
            </p>
          </div>
          <div className="space-y-2">
            <label className="block text-sm font-medium" htmlFor="model-name">
              {tr('modelName')}
            </label>
            <Input
              id="model-name"
              value={modelName}
              disabled={busy}
              aria-invalid={!!nameError}
              aria-describedby="model-name-message"
              onBlur={() => markTouched('name')}
              onChange={(event) => setModelName(event.target.value)}
            />
            <p
              id="model-name-message"
              role={nameError ? 'alert' : undefined}
              className={`text-xs ${nameError ? 'text-state-error' : 'text-text-secondary'}`}
            >
              {tr(nameError || 'modelNameHelp')}
            </p>
          </div>
          {save.isError && (
            <p role="alert" className="text-sm text-state-error">
              {tr(saveErrorKey(save.error))}
            </p>
          )}
          <footer className="flex flex-wrap justify-end gap-3">
            <Button
              variant="secondary"
              type="button"
              disabled={busy}
              onClick={onClose}
            >
              {tr('cancel')}
            </Button>
            <Button variant="accent" type="submit" disabled={busy || !valid}>
              <Check aria-hidden="true" />
              {tr(busy ? 'loading' : 'save')}
            </Button>
          </footer>
        </form>
      </div>
    </div>
  );
}
