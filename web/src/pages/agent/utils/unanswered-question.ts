import { MessageType } from '@/constants/chat';
import { isAgentRequestKey } from '@/utils/agent-request-key';

/** The question a conversation ends with and nothing answered: a turn a lost
 *  connection or a reload cut off, or one that failed. The server keeps each
 *  question under the key it was sent with, and the history of the
 *  conversation tells that key as the question's id. A page that comes back
 *  finds it there, and keeps nothing of the question in the browser. A
 *  question whose id is of another kind names no turn when it is sent again,
 *  so it is not continued under it. */
export function unansweredQuestion<
  T extends { content: string; id?: string; role: string; status?: string },
>(messages: readonly T[]) {
  const end = messages.at(-1);
  const failed =
    end?.role === MessageType.Assistant && end.status === 'failed';
  const last = failed ? messages.at(-2) : end;
  if (
    !last ||
    (failed && last.id !== end.id) ||
    last.role !== MessageType.User ||
    !isAgentRequestKey(last.id)
  ) {
    return undefined;
  }
  return last as T & { id: string };
}
