import {
  conversationKbIdsKey,
  forgetConversationKbIds,
  readConversationKbIds,
  rememberConversationKbIds,
} from '../conversation-kb-ids';

const Team = { tenantId: 'team-a', userId: 'user-1' };

describe('the knowledge bases a conversation is answered with', () => {
  beforeEach(() => {
    localStorage.clear();
  });

  it('are remembered per team, user and conversation', () => {
    const key = conversationKbIdsKey(Team, 'session-1');
    rememberConversationKbIds(key, ['kb-1', 'kb-2']);

    expect(readConversationKbIds(key)).toEqual(['kb-1', 'kb-2']);
    expect(
      readConversationKbIds(conversationKbIdsKey(Team, 'session-2')),
    ).toEqual([]);
    expect(
      readConversationKbIds(
        conversationKbIdsKey({ ...Team, userId: 'user-2' }, 'session-1'),
      ),
    ).toEqual([]);
    expect(
      readConversationKbIds(
        conversationKbIdsKey({ ...Team, tenantId: 'team-b' }, 'session-1'),
      ),
    ).toEqual([]);
  });

  it('are forgotten with an empty selection', () => {
    const key = conversationKbIdsKey(Team, 'session-1');
    rememberConversationKbIds(key, ['kb-1']);

    rememberConversationKbIds(key, []);

    expect(readConversationKbIds(key)).toEqual([]);
    expect(localStorage.getItem(key)).toBeNull();
  });

  it('ignore a stored value that is not a list of ids', () => {
    const key = conversationKbIdsKey(Team, 'session-1');
    localStorage.setItem(key, JSON.stringify({ kb_ids: ['kb-1'] }));
    expect(readConversationKbIds(key)).toEqual([]);

    localStorage.setItem(key, JSON.stringify(['kb-1', 7, null, 'kb-2']));
    expect(readConversationKbIds(key)).toEqual(['kb-1', 'kb-2']);

    localStorage.setItem(key, 'not json');
    expect(readConversationKbIds(key)).toEqual([]);
  });

  it('are all forgotten once the team is left, and nothing else is', () => {
    rememberConversationKbIds(conversationKbIdsKey(Team, 'session-1'), [
      'kb-1',
    ]);
    rememberConversationKbIds(
      conversationKbIdsKey({ ...Team, userId: 'user-2' }, 'session-3'),
      ['kb-3'],
    );
    localStorage.setItem('builtin-home-canvas-id', 'canvas-1');

    forgetConversationKbIds();

    expect(
      readConversationKbIds(conversationKbIdsKey(Team, 'session-1')),
    ).toEqual([]);
    expect(
      readConversationKbIds(
        conversationKbIdsKey({ ...Team, userId: 'user-2' }, 'session-3'),
      ),
    ).toEqual([]);
    expect(localStorage.getItem('builtin-home-canvas-id')).toBe('canvas-1');
  });

  it('do not fail when the browser has no storage', () => {
    const storage = jest
      .spyOn(window, 'localStorage', 'get')
      .mockImplementation(() => {
        throw new Error('Storage is disabled');
      });

    try {
      expect(readConversationKbIds('any')).toEqual([]);
      expect(() => rememberConversationKbIds('any', ['kb-1'])).not.toThrow();
      expect(() => forgetConversationKbIds()).not.toThrow();
    } finally {
      storage.mockRestore();
    }
  });
});
