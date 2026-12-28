import {
  GeneratedDocument,
  GeneratedDocumentFormat,
  GeneratedDocumentStatus,
} from '@/interfaces/database/generated-document';

const first = {
  format: GeneratedDocumentFormat.Pptx,
  mime_type:
    'application/vnd.openxmlformats-officedocument.presentationml.presentation',
  size: 2048,
  request: '做一份季度总结 PPT',
  created_at: '2026-12-13T08:00:00Z',
  expires_at: '2026-12-20T08:00:00Z',
  expired: false,
  saved: false,
};

export const pendingDocument: GeneratedDocument = {
  ...first,
  id: 'doc-1',
  status: GeneratedDocumentStatus.Pending,
};

export const runningDocument: GeneratedDocument = {
  ...first,
  id: 'doc-1',
  status: GeneratedDocumentStatus.Running,
  // The maker of a making of a version that keeps a heartbeat said it was
  // there: the server can say the document is being made.
  heartbeat_at: '2026-12-13T08:00:30Z',
};

export const readyDocument: GeneratedDocument = {
  ...first,
  id: 'doc-1',
  status: GeneratedDocumentStatus.Ready,
  filename: '季度总结.pptx',
  kind: 'slides',
  path: 'template',
  model: 'gpt-x',
  session_id: 'session-1',
  canvas_id: 'canvas-1',
  pages: [
    { index: 1, url: '/api/v1/generated-documents/doc-1/pages/1' },
    { index: 2, url: '/api/v1/generated-documents/doc-1/pages/2' },
  ],
  download_url: '/api/v1/generated-documents/doc-1/download',
  preview_url: '/api/v1/generated-documents/doc-1/pages/1',
};

export const failedDocument: GeneratedDocument = {
  ...readyDocument,
  status: GeneratedDocumentStatus.Failed,
  pages: undefined,
  download_url: undefined,
  preview_url: undefined,
  error:
    'the document could not be generated: the document service is unavailable',
};

export const expiredDocument: GeneratedDocument = {
  ...readyDocument,
  status: GeneratedDocumentStatus.Expired,
  expired: true,
  pages: undefined,
  download_url: undefined,
  preview_url: undefined,
};

export const savedDocument: GeneratedDocument = {
  ...readyDocument,
  saved: true,
  saved_to: 'dataset:kb-1,kb-2',
};

// What asking again answers: the document of the new try, still being made.
export const askedAgain: GeneratedDocument = {
  ...pendingDocument,
  id: 'doc-9',
};

// What a revision answers: the new version, still being made.
export const revised: GeneratedDocument = {
  ...pendingDocument,
  id: 'doc-2',
  parent_id: 'doc-1',
};

// What a call answers: HTTP 200, and in the body's code whether it went well.
export const answer = (document: unknown) => ({
  data: { code: 0, data: document },
});

// What a request the server did not answer 200 throws.
export const refused = (code: number, message: string) => ({
  response: { status: code, data: { code, message } },
});
