import {
  GeneratedDocument,
  GeneratedDocumentFormat,
  GeneratedDocumentKindMessageExport,
  GeneratedDocumentStage,
  GeneratedDocumentStatus,
  GeneratedDocumentStep,
} from '@/interfaces/database/generated-document';
import {
  canRemakeGeneratedDocument,
  canReviseGeneratedDocument,
  carriedGeneratedDocumentIds,
  getGeneratedDocumentFormat,
  getGeneratedDocumentMaking,
  getGeneratedDocumentPageCount,
  getGeneratedDocumentProgress,
  getGeneratedDocumentStatusName,
  groupGeneratedDocumentFamilies,
  isGeneratedDocumentDownloadInfo,
  isGeneratedDocumentInterrupted,
  isGeneratedDocumentTimeSet,
  parseGeneratedDocumentSavedTo,
  tasksOfTurns,
  toAttachmentDownloadInfo,
  toGeneratedDocumentFormat,
  toGeneratedDocumentSnapshot,
  toGeneratedDocumentStage,
} from '../generated-document-utils';
import { readyDocument } from '../test-support/documents';

const entry = {
  doc_id: 'doc-1',
  filename: '季度总结.pptx',
  mime_type:
    'application/vnd.openxmlformats-officedocument.presentationml.presentation',
  size: 2048,
};

// What the Message node tells of the file it exported a message as.
const exported = {
  doc_id: 'doc-7',
  format: 'pdf',
  file_name: '会议纪要.pdf',
  filename: '会议纪要.pdf',
  download_url: '/api/v1/generated-documents/doc-7/download',
  preview_url: '/api/v1/generated-documents/doc-7/pages/1',
  status: GeneratedDocumentStatus.Ready,
  expires_at: '2026-12-20T08:00:00Z',
  expired: false,
  saved: false,
};

describe('isGeneratedDocumentDownloadInfo', () => {
  it('knows an entry that tells of a generated document', () => {
    expect(
      isGeneratedDocumentDownloadInfo({
        ...entry,
        status: GeneratedDocumentStatus.Ready,
      }),
    ).toBe(true);
  });

  // An attachment of another kind has no state: it is only a file.
  it('does not take an entry without a status for one', () => {
    expect(isGeneratedDocumentDownloadInfo(entry)).toBe(false);
  });
});

describe('getGeneratedDocumentFormat', () => {
  it('reads the format from what the file is named', () => {
    expect(getGeneratedDocumentFormat('报告.docx')).toBe(
      GeneratedDocumentFormat.Docx,
    );
    expect(getGeneratedDocumentFormat('DECK.PPTX')).toBe(
      GeneratedDocumentFormat.Pptx,
    );
    expect(getGeneratedDocumentFormat('a.pdf')).toBe(
      GeneratedDocumentFormat.Pdf,
    );
    expect(getGeneratedDocumentFormat('notes.md')).toBe(
      GeneratedDocumentFormat.Markdown,
    );
    expect(getGeneratedDocumentFormat('page.html')).toBe(
      GeneratedDocumentFormat.Html,
    );
    expect(getGeneratedDocumentFormat('readme.txt')).toBe(
      GeneratedDocumentFormat.Txt,
    );
    expect(getGeneratedDocumentFormat('表.xlsx')).toBe(
      GeneratedDocumentFormat.Xlsx,
    );
  });

  it('takes what the file is over what it is named', () => {
    expect(
      getGeneratedDocumentFormat('report.pdf', 'text/plain; charset=utf-8'),
    ).toBe(GeneratedDocumentFormat.Txt);
  });

  // Of these only the document itself says which it is.
  it('tells a deck of page pictures as any other deck', () => {
    expect(getGeneratedDocumentFormat('相册.pptx')).toBe(
      GeneratedDocumentFormat.Pptx,
    );
    expect(getGeneratedDocumentFormat('相册.pptx', entry.mime_type)).toBe(
      GeneratedDocumentFormat.Pptx,
    );
  });

  it('says nothing of a file it does not know', () => {
    expect(getGeneratedDocumentFormat('archive.zip')).toBeUndefined();
    expect(getGeneratedDocumentFormat('noextension')).toBeUndefined();
    expect(getGeneratedDocumentFormat(undefined)).toBeUndefined();
  });
});

describe('toGeneratedDocumentFormat', () => {
  it('names the format a value says, and nothing else', () => {
    expect(toGeneratedDocumentFormat('pptx-images')).toBe(
      GeneratedDocumentFormat.PptxImages,
    );
    expect(toGeneratedDocumentFormat('docx')).toBe(
      GeneratedDocumentFormat.Docx,
    );
    expect(toGeneratedDocumentFormat('deck')).toBeUndefined();
    expect(toGeneratedDocumentFormat(undefined)).toBeUndefined();
  });
});

describe('toGeneratedDocumentSnapshot', () => {
  it('carries over what the entry told of the document', () => {
    const page = { index: 1, url: '/api/v1/generated-documents/doc-1/pages/1' };
    const snapshot = toGeneratedDocumentSnapshot({
      ...entry,
      status: GeneratedDocumentStatus.Ready,
      kind: 'slides',
      expired: false,
      saved: true,
      expires_at: '2026-12-20T08:00:00Z',
      pages: [page],
      issues: ['第 3 页文字太多'],
      changes: [{ what: '精简了第 3 页', why: '文字太多' }],
      tags: [{ label: '文字太多', feedback: '请精简每页的文字' }],
      question: { a: '更详细', b: '更简短' },
      notes: ['封面由系统补上'],
    });

    expect(snapshot).toMatchObject({
      id: 'doc-1',
      status: GeneratedDocumentStatus.Ready,
      filename: '季度总结.pptx',
      format: GeneratedDocumentFormat.Pptx,
      kind: 'slides',
      mime_type: entry.mime_type,
      size: 2048,
      expires_at: '2026-12-20T08:00:00Z',
      expired: false,
      saved: true,
      pages: [page],
      issues: ['第 3 页文字太多'],
      changes: [{ what: '精简了第 3 页', why: '文字太多' }],
      tags: [{ label: '文字太多', feedback: '请精简每页的文字' }],
      question: { a: '更详细', b: '更简短' },
      notes: ['封面由系统补上'],
      preview_url: page.url,
    });
  });

  // A document still being made has no pages: the first page is not known.
  it('says of what the entry left out that it is not there', () => {
    const snapshot = toGeneratedDocumentSnapshot({
      ...entry,
      status: GeneratedDocumentStatus.Pending,
    });
    expect(snapshot.expired).toBe(false);
    expect(snapshot.saved).toBe(false);
    expect(snapshot.pages).toBeUndefined();
    expect(snapshot.preview_url).toBeUndefined();
    expect(snapshot.download_url).toBeUndefined();
  });

  it('believes the format the entry says over what the file is named', () => {
    expect(
      toGeneratedDocumentSnapshot({
        ...entry,
        status: GeneratedDocumentStatus.Ready,
        format: 'pptx-images',
      }).format,
    ).toBe(GeneratedDocumentFormat.PptxImages);
    // An entry that says nothing the card knows leaves it to the file.
    expect(
      toGeneratedDocumentSnapshot({
        ...entry,
        status: GeneratedDocumentStatus.Ready,
        format: 'deck',
      }).format,
    ).toBe(GeneratedDocumentFormat.Pptx);
  });
});

describe('toAttachmentDownloadInfo', () => {
  it('makes of it the download entry its card is read from', () => {
    expect(toAttachmentDownloadInfo(exported)).toEqual({
      doc_id: 'doc-7',
      format: 'pdf',
      kind: 'message_export',
      filename: '会议纪要.pdf',
      url: '/api/v1/generated-documents/doc-7/download',
      preview_url: '/api/v1/generated-documents/doc-7/pages/1',
      status: GeneratedDocumentStatus.Ready,
      expires_at: '2026-12-20T08:00:00Z',
      expired: false,
      saved: false,
    });
    expect(
      isGeneratedDocumentDownloadInfo(toAttachmentDownloadInfo(exported)),
    ).toBe(true);
  });

  it('names the file by its one name when the other is left out', () => {
    expect(
      toAttachmentDownloadInfo({ ...exported, filename: undefined }).filename,
    ).toBe('会议纪要.pdf');
  });
});

describe('getGeneratedDocumentPageCount', () => {
  const page = (index: number) => ({
    index,
    url: `/api/v1/generated-documents/doc-1/pages/${index}`,
  });

  it('counts the pages of a document', () => {
    expect(getGeneratedDocumentPageCount([page(1), page(2)])).toBe(2);
  });

  // A page the document service could not take a picture of is not offered:
  // the document is no shorter for it.
  it('is not thrown off by a page that was left out', () => {
    expect(getGeneratedDocumentPageCount([page(1), page(3), page(4)])).toBe(4);
  });

  it('says nothing of a document without pages', () => {
    expect(getGeneratedDocumentPageCount()).toBe(0);
    expect(getGeneratedDocumentPageCount([])).toBe(0);
  });
});

describe('parseGeneratedDocumentSavedTo', () => {
  it('reads a document saved to the personal files', () => {
    expect(parseGeneratedDocumentSavedTo('file:42')).toEqual({
      fileId: '42',
      datasetIds: [],
    });
  });

  it('reads a document saved to datasets', () => {
    expect(parseGeneratedDocumentSavedTo('dataset:a,b')).toEqual({
      datasetIds: ['a', 'b'],
    });
  });

  it('reads nothing saved out of anything else', () => {
    expect(parseGeneratedDocumentSavedTo(undefined)).toEqual({
      datasetIds: [],
    });
    expect(parseGeneratedDocumentSavedTo('')).toEqual({ datasetIds: [] });
    expect(parseGeneratedDocumentSavedTo('dataset:')).toEqual({
      datasetIds: [],
    });
    expect(parseGeneratedDocumentSavedTo('somewhere')).toEqual({
      datasetIds: [],
    });
  });
});

describe('isGeneratedDocumentTimeSet', () => {
  it('tells a moment from the zero time the server writes for none', () => {
    expect(isGeneratedDocumentTimeSet('2026-12-20T08:00:00Z')).toBe(true);
    expect(isGeneratedDocumentTimeSet('0001-01-01T00:00:00Z')).toBe(false);
    expect(isGeneratedDocumentTimeSet('')).toBe(false);
    expect(isGeneratedDocumentTimeSet(undefined)).toBe(false);
  });
});

describe('canReviseGeneratedDocument', () => {
  const laidOut = {
    status: GeneratedDocumentStatus.Ready,
    path: 'template',
    format: GeneratedDocumentFormat.Pptx,
  };

  it('is said of a finished document a model laid out', () => {
    expect(canReviseGeneratedDocument(laidOut)).toBe(true);
  });

  // The server refuses to revise text that was only written to a file.
  it('is not said of text that was only written out', () => {
    expect(
      canReviseGeneratedDocument({
        ...laidOut,
        format: GeneratedDocumentFormat.Markdown,
      }),
    ).toBe(false);
    expect(
      canReviseGeneratedDocument({
        ...laidOut,
        format: GeneratedDocumentFormat.Docx,
        path: 'text',
      }),
    ).toBe(false);
  });

  it('is not said of a document that is not finished', () => {
    expect(
      canReviseGeneratedDocument({
        ...laidOut,
        status: GeneratedDocumentStatus.Pending,
      }),
    ).toBe(false);
    expect(
      canReviseGeneratedDocument({
        ...laidOut,
        status: GeneratedDocumentStatus.Expired,
      }),
    ).toBe(false);
  });

  // A message's export is the message's own text, however it was laid out:
  // the server refuses to revise it.
  it("is not said of a message's export", () => {
    expect(
      canReviseGeneratedDocument({
        ...laidOut,
        kind: GeneratedDocumentKindMessageExport,
      }),
    ).toBe(false);
    // What the card is given before the document is read says so too.
    const told = toAttachmentDownloadInfo(exported);
    expect(isGeneratedDocumentDownloadInfo(told)).toBe(true);
    if (!isGeneratedDocumentDownloadInfo(told)) {
      return;
    }
    expect(canReviseGeneratedDocument(toGeneratedDocumentSnapshot(told))).toBe(
      false,
    );
  });
});

describe('canRemakeGeneratedDocument', () => {
  const failed = {
    status: GeneratedDocumentStatus.Failed,
    request: '做一份季度总结 PPT',
    path: 'template',
    format: GeneratedDocumentFormat.Pptx,
  };

  it('is said of an expired document, which the server makes again', () => {
    expect(
      canRemakeGeneratedDocument({
        ...failed,
        status: GeneratedDocumentStatus.Expired,
      }),
    ).toBe(true);
  });

  // A spreadsheet is a file kept as it was: the server refuses to make it.
  it('is not said of an expired spreadsheet', () => {
    expect(
      canRemakeGeneratedDocument({
        ...failed,
        status: GeneratedDocumentStatus.Expired,
        format: GeneratedDocumentFormat.Xlsx,
      }),
    ).toBe(false);
  });

  // The server makes a failed document again from what was kept of the ask;
  // what it refuses of that it says when asked.
  it('is said of a failed document, whatever was asked for it', () => {
    const unsaid = { ...failed, request: '' };
    const writtenOut = {
      ...failed,
      format: GeneratedDocumentFormat.Html,
      path: 'text',
    };
    expect(canRemakeGeneratedDocument(failed)).toBe(true);
    expect(canRemakeGeneratedDocument(unsaid)).toBe(true);
    expect(canRemakeGeneratedDocument(writtenOut)).toBe(true);
  });

  it('is not said of a document that is fine or still being made', () => {
    expect(
      canRemakeGeneratedDocument({
        ...failed,
        status: GeneratedDocumentStatus.Ready,
      }),
    ).toBe(false);
    expect(
      canRemakeGeneratedDocument({
        ...failed,
        status: GeneratedDocumentStatus.Running,
      }),
    ).toBe(false);
  });
});

describe('carriedGeneratedDocumentIds', () => {
  it('collects the documents the messages carry, once each', () => {
    const first = { doc_id: 'doc-1', filename: '季度总结.pptx' };
    const second = { doc_id: 'doc-2', filename: '纪要.pdf' };
    const messageExport = { doc_id: 'doc-7', file_name: '会议纪要.pdf' };

    expect(
      carriedGeneratedDocumentIds([
        { downloads: [first, second] },
        { downloads: [second], attachment: messageExport },
        {},
      ]),
    ).toEqual(new Set(['doc-1', 'doc-2', 'doc-7']));
  });

  it('collects nothing from messages that carry no document', () => {
    expect(carriedGeneratedDocumentIds([{}, { downloads: [] }])).toEqual(
      new Set(),
    );
  });
});

describe('groupGeneratedDocumentFamilies', () => {
  const document = (id: string, parent_id?: string) => ({
    ...readyDocument,
    id,
    parent_id,
  });
  const ids = (families: ReturnType<typeof groupGeneratedDocumentFamilies>) =>
    families.map((family) => family.map((member) => member.id));

  // A revision is a version of the document it was made of: one card shows
  // the family, by its newest version.
  it('keeps the versions of a document together, newest first', () => {
    expect(
      ids(
        groupGeneratedDocumentFamilies([
          document('doc-3', 'doc-2'),
          document('doc-2', 'doc-1'),
          document('doc-1'),
        ]),
      ),
    ).toEqual([['doc-3', 'doc-2', 'doc-1']]);
  });

  it('keeps two remakes of a document with it', () => {
    expect(
      ids(
        groupGeneratedDocumentFamilies([
          document('again-2', 'doc-1'),
          document('other'),
          document('again-1', 'doc-1'),
          document('doc-1'),
        ]),
      ),
    ).toEqual([['again-2', 'again-1', 'doc-1'], ['other']]);
  });

  // What was asked for apart is apart: another format of the same subject,
  // or another proposal made of the same request.
  it('leaves apart what was asked for apart', () => {
    const deck = {
      ...document('deck'),
      format: GeneratedDocumentFormat.Pptx,
    };
    const pdf = {
      ...document('pdf'),
      format: GeneratedDocumentFormat.Pdf,
      request: deck.request,
    };

    expect(ids(groupGeneratedDocumentFamilies([pdf, deck]))).toEqual([
      ['pdf'],
      ['deck'],
    ]);
  });

  it('takes a document whose parent is not listed for a first version', () => {
    expect(
      ids(groupGeneratedDocumentFamilies([document('doc-2', 'doc-1')])),
    ).toEqual([['doc-2']]);
  });

  // The server names the family of each row. A list is one page of the
  // conversation: the first version of a family may be on another page, and
  // the versions of one may branch.
  const ofFamily = (id: string, parent_id: string, family_id: string) => ({
    ...readyDocument,
    id,
    parent_id,
    family_id,
  });

  it('keeps a revision with its family when the first version is on another page', () => {
    expect(
      ids(
        groupGeneratedDocumentFamilies([
          ofFamily('doc-9', 'doc-8', 'doc-1'),
          ofFamily('other', '', 'other'),
          ofFamily('doc-8', 'doc-1', 'doc-1'),
        ]),
      ),
    ).toEqual([['doc-9', 'doc-8'], ['other']]);
  });

  // Each version keeps the document it was made of: a branch is not
  // straightened into a line.
  it('keeps the branches of one family together and each branch its own', () => {
    const [family] = groupGeneratedDocumentFamilies([
      ofFamily('branch-2', 'doc-1', 'doc-1'),
      ofFamily('doc-3', 'doc-2', 'doc-1'),
      ofFamily('doc-2', 'doc-1', 'doc-1'),
      ofFamily('branch-1', 'doc-1', 'doc-1'),
    ]);
    expect(family.map((member) => member.id)).toEqual([
      'branch-2',
      'doc-3',
      'doc-2',
      'branch-1',
    ]);
    expect(family.map((member) => member.parent_id)).toEqual([
      'doc-1',
      'doc-2',
      'doc-1',
      'doc-1',
    ]);
  });

  // What was asked for apart is a family of its own: another format of the
  // same subject, or another proposal.
  it('leaves apart what the server names families of their own', () => {
    expect(
      ids(
        groupGeneratedDocumentFamilies([
          ofFamily('pdf', '', 'pdf'),
          ofFamily('proposal-2', '', 'proposal-2'),
          ofFamily('deck', '', 'deck'),
          ofFamily('proposal-1', '', 'proposal-1'),
        ]),
      ),
    ).toEqual([['pdf'], ['proposal-2'], ['deck'], ['proposal-1']]);
  });

  // A row the server names no family for is grouped by the first version of
  // it that is listed, as before.
  it('groups by the listed parents a row that names no family', () => {
    expect(
      ids(
        groupGeneratedDocumentFamilies([
          document('doc-2', 'doc-1'),
          ofFamily('doc-1', '', 'doc-1'),
          document('doc-4', 'doc-3'),
        ]),
      ),
    ).toEqual([['doc-2', 'doc-1'], ['doc-4']]);
  });
});

describe('toGeneratedDocumentStage', () => {
  it('names a step the server keeps', () => {
    expect(toGeneratedDocumentStage('writing')).toBe(
      GeneratedDocumentStage.Writing,
    );
    expect(toGeneratedDocumentStage(GeneratedDocumentStage.Saving)).toBe(
      GeneratedDocumentStage.Saving,
    );
  });

  // A step this does not know is left out, not guessed at.
  it('says nothing of a step it does not know, or of none', () => {
    expect(toGeneratedDocumentStage('rendering')).toBeUndefined();
    expect(toGeneratedDocumentStage('')).toBeUndefined();
    expect(toGeneratedDocumentStage(undefined)).toBeUndefined();
  });
});

describe('getGeneratedDocumentMaking', () => {
  // What the server tells while a document is being written: planning began,
  // then writing.
  const planning: GeneratedDocumentStep = {
    stage: GeneratedDocumentStage.Planning,
    at: '2026-12-26T08:00:00Z',
  };
  const writing: GeneratedDocumentStep = {
    stage: GeneratedDocumentStage.Writing,
    at: '2026-12-26T08:00:20Z',
  };

  it('tells of the step a making is in, and of those it entered', () => {
    expect(
      getGeneratedDocumentMaking({
        stage: writing.stage,
        steps: [planning, writing],
      }),
    ).toEqual({
      stage: GeneratedDocumentStage.Writing,
      steps: [planning, writing],
    });
  });

  // A document made before steps were kept, or one that began none: only that
  // it is being made is known.
  it('tells of no step a document does not carry', () => {
    expect(getGeneratedDocumentMaking({})).toEqual({
      stage: undefined,
      steps: [],
    });
    expect(getGeneratedDocumentMaking({ steps: [] })).toEqual({
      stage: undefined,
      steps: [],
    });
  });

  it('leaves out a step it does not know', () => {
    const rendering = {
      stage: 'rendering',
      at: planning.at,
    } as unknown as GeneratedDocumentStep;
    expect(getGeneratedDocumentMaking({ steps: [rendering] })).toEqual({
      stage: undefined,
      steps: [],
    });
  });
});

describe('getGeneratedDocumentProgress', () => {
  const writing: GeneratedDocumentStep = {
    stage: GeneratedDocumentStage.Writing,
    at: '2026-12-26T08:00:20Z',
  };
  const running = (document: Partial<GeneratedDocument>) =>
    getGeneratedDocumentProgress({
      status: GeneratedDocumentStatus.Running,
      ...document,
    });

  // The maker reports being there, and told of the step it is in.
  it('tells of the step a making is in whose maker reports being there', () => {
    expect(
      running({ heartbeat_at: '2026-12-26T08:00:30Z', stage: writing.stage }),
    ).toEqual({ state: 'step', stage: GeneratedDocumentStage.Writing });
  });

  it('tells only that it is being made while no step was told of', () => {
    expect(running({ heartbeat_at: '2026-12-26T08:00:30Z' })).toEqual({
      state: 'making',
    });
  });

  it('tells of a waiting document that it is queued, whatever else it carries', () => {
    expect(
      getGeneratedDocumentProgress({
        status: GeneratedDocumentStatus.Pending,
        heartbeat_at: '2026-12-26T08:00:30Z',
        stage: writing.stage,
      }),
    ).toEqual({ state: 'queued' });
    expect(
      getGeneratedDocumentProgress({ status: GeneratedDocumentStatus.Pending }),
    ).toEqual({ state: 'queued' });
  });

  // A making of a version that kept no heartbeat, or one told of the zero
  // time: the server cannot say it is still being made.
  it('tells that it cannot be confirmed while the maker reports nothing', () => {
    expect(running({ stage: writing.stage })).toEqual({ state: 'unconfirmed' });
    expect(running({ heartbeat_at: '0001-01-01T00:00:00Z' })).toEqual({
      state: 'unconfirmed',
    });
  });

  it('tells nothing of a document that is not being made', () => {
    expect(
      getGeneratedDocumentProgress({
        status: GeneratedDocumentStatus.Ready,
        heartbeat_at: '2026-12-26T08:00:30Z',
      }),
    ).toBeUndefined();
    expect(
      getGeneratedDocumentProgress({ status: GeneratedDocumentStatus.Failed }),
    ).toBeUndefined();
  });
});

describe('isGeneratedDocumentInterrupted', () => {
  it('is said only of a failed document the server says it of', () => {
    expect(
      isGeneratedDocumentInterrupted({
        status: GeneratedDocumentStatus.Failed,
        interrupted: true,
      }),
    ).toBe(true);
    expect(
      isGeneratedDocumentInterrupted({
        status: GeneratedDocumentStatus.Failed,
      }),
    ).toBe(false);
    expect(
      isGeneratedDocumentInterrupted({
        status: GeneratedDocumentStatus.Running,
        interrupted: true,
      }),
    ).toBe(false);
  });
});

describe('getGeneratedDocumentStatusName', () => {
  it('names the status as the server keeps it', () => {
    expect(
      getGeneratedDocumentStatusName({
        status: GeneratedDocumentStatus.Ready,
      }),
    ).toBe(GeneratedDocumentStatus.Ready);
  });

  it('names a failed document whose making was cut off interrupted', () => {
    expect(
      getGeneratedDocumentStatusName({
        status: GeneratedDocumentStatus.Failed,
        interrupted: true,
      }),
    ).toBe('interrupted');
  });

  it('names a running document whose maker reports nothing unconfirmed', () => {
    expect(
      getGeneratedDocumentStatusName({
        status: GeneratedDocumentStatus.Running,
      }),
    ).toBe('unconfirmed');
    expect(
      getGeneratedDocumentStatusName({
        status: GeneratedDocumentStatus.Running,
        heartbeat_at: '2026-12-26T08:00:30Z',
      }),
    ).toBe(GeneratedDocumentStatus.Running);
  });
});

describe('tasksOfTurns', () => {
  // A document of the conversation, bound to the question that asked for it
  // unless told else.
  const ofTurn = (id: string, told: Partial<GeneratedDocument> = {}) => ({
    ...readyDocument,
    id,
    session_id: 'session-1',
    message_id: 'question-1',
    family_id: id,
    ...told,
  });
  // Each turn and the documents it shows, oldest first.
  const shownBy = (
    documents: GeneratedDocument[],
    told: {
      turns?: string[];
      shown?: string[];
      sessionId?: string;
    } = {},
  ) => {
    const tasks = tasksOfTurns(documents, {
      sessionId: told.sessionId ?? 'session-1',
      turns: new Set(told.turns ?? ['question-1']),
      shown: new Set(told.shown ?? []),
    });
    return [...tasks].map(([turn, ofTurn]) => [
      turn,
      ofTurn.map((document) => document.id),
    ]);
  };

  it('names the document a turn asked for, that no message shows', () => {
    expect(shownBy([ofTurn('doc-1')])).toEqual([['question-1', ['doc-1']]]);
  });

  // Its card is in the message that carries it, whichever version that is.
  it('leaves out a family a message shows, by any of its versions', () => {
    const revision = ofTurn('doc-2', {
      parent_id: 'doc-1',
      family_id: 'doc-1',
    });
    expect(shownBy([revision, ofTurn('doc-1')], { shown: ['doc-1'] })).toEqual(
      [],
    );
    expect(shownBy([revision, ofTurn('doc-1')], { shown: ['doc-2'] })).toEqual(
      [],
    );
  });

  it('takes no document of another conversation', () => {
    expect(
      shownBy([ofTurn('doc-1', { session_id: 'session-2' })]),
    ).toEqual([]);
    // Nor any while the conversation is not named.
    expect(
      tasksOfTurns([ofTurn('doc-1')], {
        sessionId: undefined,
        turns: new Set(['question-1']),
        shown: new Set(),
      }).size,
    ).toBe(0);
  });

  it('takes no document of a turn that is not among these', () => {
    expect(shownBy([ofTurn('doc-1', { message_id: 'question-9' })])).toEqual(
      [],
    );
    // Asked for by a call rather than by a message, or made before the server
    // kept which message asked.
    expect(
      shownBy([ofTurn('doc-1', { message_id: undefined })]),
    ).toEqual([]);
  });

  // One card for a family, under the turn that asked for its newest version a
  // question asked for; the versions before are a step away in that card.
  it('keeps one card for a family, under the turn of its newest version', () => {
    const second = ofTurn('doc-2', {
      message_id: 'question-2',
      family_id: 'doc-1',
      parent_id: 'doc-1',
    });
    expect(
      shownBy([second, ofTurn('doc-1')], { turns: ['question-1', 'question-2'] }),
    ).toEqual([['question-2', ['doc-2']]]);
  });

  // Another format of the same subject, or another proposal, is a document
  // of its own: the turn shows a card for each.
  it('keeps apart what a turn asked for apart', () => {
    const pdf = ofTurn('pdf', {
      family_id: 'pdf',
      format: GeneratedDocumentFormat.Pdf,
    });
    expect(shownBy([pdf, ofTurn('deck')])).toEqual([
      ['question-1', ['pdf', 'deck']],
    ]);
  });
});
