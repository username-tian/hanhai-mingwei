import type { IEventList } from '@/hooks/use-send-message';
import {
  GeneratedDocument,
  isGeneratedDocumentMaking,
} from '@/interfaces/database/generated-document';
import { getGeneratedDocumentProgress } from '@/components/document-download-button/generated-document-utils';
import {
  ArrowLeft,
  ChevronDown,
  CircleAlert,
  LoaderCircle,
  MessageSquareMore,
} from 'lucide-react';
import { useMemo } from 'react';
import { useTranslation } from 'react-i18next';

type Phase =
  | 'waiting'
  | 'working'
  | 'searching'
  | 'document'
  | 'documentFailed'
  | 'replying'
  | 'input'
  | 'finishing';

// The tools of the document pipeline. What they did is told once, in the
// event of the node that ran them: no event tells of a tool while it runs.
const DocumentTools = new Set(['generate_document', 'revise_document']);

// Whether each document tool a finished node ran failed. Only the name and
// the outcome are read: the arguments and the result are private.
function failedDocuments(data: unknown) {
  const outputs = (data as { outputs?: unknown } | null)?.outputs;
  const receipts = (outputs as { tool_invocations?: unknown } | null)
    ?.tool_invocations;
  if (!Array.isArray(receipts)) {
    return [];
  }
  return receipts
    .filter((receipt) => DocumentTools.has(String(receipt?.tool_name)))
    .map((receipt) => receipt?.status === 'error');
}

// Keep only public stage names. The event payload can contain private text,
// internal node labels and model output, none of which belong in this strip.
function observedStages(events: IEventList, owner?: string) {
  const stages: Phase[] = [];
  let thinking = false;
  function add(stage: Phase) {
    if (stages.at(-1) !== stage) stages.push(stage);
  }
  for (const frame of events) {
    if (!frame || (owner && frame.session_id && owner !== frame.session_id))
      continue;
    const data = frame.data;
    switch (frame.event) {
      case 'workflow_started':
        add('working');
        break;
      case 'node_started': {
        const type =
          data && typeof data === 'object' && 'component_type' in data
            ? String(data.component_type).toLowerCase()
            : '';
        if (type === 'retrieval') add('searching');
        else if (type === 'docsgenerator' || type === 'docgenerator')
          add('document');
        else if (type !== 'message' || !stages.length) add('working');
        break;
      }
      case 'node_finished': {
        if (stages.at(-1) === 'searching' || stages.at(-1) === 'document')
          add('working');
        // What the tools of the node did is known only now: a document was
        // made or revised, or that failed.
        for (const failed of failedDocuments(data)) {
          add(failed ? 'documentFailed' : 'document');
        }
        break;
      }
      case 'message':
        if (!data || typeof data !== 'object') break;
        if ('start_to_think' in data && data.start_to_think) {
          thinking = true;
          add('working');
        }
        if ('end_to_think' in data && data.end_to_think) thinking = false;
        if (
          !thinking &&
          'content' in data &&
          typeof data.content === 'string' &&
          data.content.trim()
        )
          add('replying');
        break;
      case 'user_inputs':
      case 'waiting_for_user':
        add('input');
        break;
      case 'workflow_finished':
        if (stages.at(-1) !== 'input') add('finishing');
        break;
    }
  }
  return stages.length ? stages : (['waiting'] as Phase[]);
}

export function SessionProgress({
  events = [],
  owner,
  tasks = [],
  onReturn,
}: {
  events?: IEventList;
  owner?: string;
  /** The documents the turn being answered asked for, as the server tells of
   *  them. No event tells of a document while a tool makes it: what the server
   *  keeps of its making is said instead, and no more than that. */
  tasks?: GeneratedDocument[];
  onReturn?: () => void;
}) {
  const { t } = useTranslation();
  const eventStages = useMemo(
    () => observedStages(events, owner),
    [events, owner],
  );
  // A document the turn has not finished making is what is going on,
  // whatever the last event said, but not over an answer the assistant waits
  // for: the user's part comes first. Only what the server told of it is
  // said: the step it is in, or that it is queued, or that it cannot be said
  // to be still being made.
  const making =
    eventStages.at(-1) === 'input'
      ? undefined
      : tasks.find((task) => isGeneratedDocumentMaking(task.status));
  const progress = making ? getGeneratedDocumentProgress(making) : undefined;
  const stages: Phase[] =
    making && eventStages.at(-1) !== 'document'
      ? [...eventStages, 'document']
      : eventStages;
  const active = stages[stages.length - 1];
  const told =
    progress?.state === 'step'
      ? t(`generatedDocument.making.${progress.stage}`)
      : progress?.state === 'queued'
        ? t('generatedDocument.queued')
        : progress?.state === 'unconfirmed'
          ? t('generatedDocument.unconfirmed')
          : t('explore.progress.document');
  const said = (phase: Phase, current: boolean) =>
    current && phase === 'document' && progress
      ? told
      : t(`explore.progress.${phase}`);
  if (onReturn) {
    return (
      <button
        type="button"
        className="mb-3 inline-flex items-center gap-2 text-sm text-text-primary hover:underline"
        onClick={onReturn}
      >
        <ArrowLeft aria-hidden className="size-4" />
        {t('explore.progress.back')}
      </button>
    );
  }
  return (
    <div className="mb-3 flex flex-wrap items-start gap-x-4 gap-y-1 text-sm text-text-secondary">
      <span
        role="status"
        aria-atomic="true"
        className="inline-flex items-center gap-2 font-medium text-text-primary"
      >
        {active === 'input' ? (
          <MessageSquareMore aria-hidden className="size-4" />
        ) : active === 'documentFailed' ? (
          // A failure is over, not on its way: nothing spins beside it.
          <CircleAlert aria-hidden className="size-4" />
        ) : (
          <LoaderCircle
            aria-hidden
            className="size-4 motion-safe:animate-spin"
          />
        )}
        {said(active, true)}
      </span>
      {stages.length > 1 && (
        <details className="group min-w-0">
          <summary className="inline-flex cursor-pointer list-none items-center gap-1 hover:text-text-primary">
            {t('explore.progress.details')}
            <ChevronDown
              aria-hidden
              className="size-3.5 group-open:rotate-180"
            />
          </summary>
          <ol className="mt-1 max-h-24 list-decimal overflow-y-auto pl-5 text-xs leading-5">
            {stages.map((stage, i) => (
              <li
                key={i}
                aria-current={i === stages.length - 1 ? 'step' : undefined}
              >
                {said(stage, i === stages.length - 1)}
              </li>
            ))}
          </ol>
        </details>
      )}
    </div>
  );
}
