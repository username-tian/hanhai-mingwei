import {
  NewSessionDraftKey,
  pairUploads,
  SessionDraft,
  swapSessionDraft,
} from '../session-drafts';

const typed = (text: string): SessionDraft => ({ text, uploads: [] });

describe('swapSessionDraft', () => {
  it('keeps what was typed with the session it was typed in', () => {
    const drafts = new Map<string, SessionDraft>();

    expect(
      swapSessionDraft(drafts, 'session-a', 'session-b', typed('for a')),
    ).toBeNull();
    expect(
      swapSessionDraft(drafts, 'session-b', 'session-a', typed('for b')),
    ).toEqual(typed('for a'));
    expect(
      swapSessionDraft(drafts, 'session-a', 'session-b', typed('changed')),
    ).toEqual(typed('for b'));
    expect(drafts.get('session-a')).toEqual(typed('changed'));
  });

  it('leaves nothing behind a question that was sent', () => {
    const drafts = new Map<string, SessionDraft>([
      [NewSessionDraftKey, typed('sent question')],
    ]);

    expect(
      swapSessionDraft(drafts, NewSessionDraftKey, 'session-created', null),
    ).toBeNull();
    expect(drafts.has(NewSessionDraftKey)).toBe(false);
  });

  it('carries the attachments with the text', () => {
    const file = new File(['report'], 'report.pdf');
    const uploaded = { id: 'upload-1' } as never;
    const drafts = new Map<string, SessionDraft>();
    const left = { text: 'see attached', uploads: pairUploads([uploaded], [file]) };

    swapSessionDraft(drafts, 'session-a', NewSessionDraftKey, left);
    const restored = swapSessionDraft(
      drafts,
      NewSessionDraftKey,
      'session-a',
      null,
    );

    expect(restored).toEqual(left);
    expect(restored?.uploads[0].file.name).toBe('report.pdf');
  });
});
