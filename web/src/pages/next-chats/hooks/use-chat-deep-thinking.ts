import { useFetchChat } from '@/hooks/use-chat-request';
import { useModelThinkingSupport } from '@/hooks/use-llm-request';
import { thinkingChoice } from '@/services/chat-completion-stream';
import { ThinkingSupport } from '@/utils/model-capability';

/**
 * Deep thinking for the chat input: whether the chat answers with it by
 * default, and whether the model it answers with can think at all.
 *
 * The switch starts off whatever the model does by default: whether a question
 * is thought about is the user's choice. What stands is the chat's own saved
 * setting, which says whether it answers with deep thinking.
 */
export function useChatDeepThinking() {
  const { data: currentDialog, loading: chatLoading } = useFetchChat();

  // The dialog names the user whose models are listed; until it has loaded
  // there is nobody to ask and the verdict stays open.
  const thinkingSupport = useModelThinkingSupport(
    currentDialog?.llm_id,
    currentDialog?.tenant_id,
    chatLoading ? null : (currentDialog?.user_id ?? null),
  );

  return {
    // A model the list says cannot think hides the toggle; one it says
    // nothing about leaves the decision to the model.
    showDeepThinking: thinkingSupport !== ThinkingSupport.Unsupported,
    thinkingSupport,
    defaultDeepThinking:
      thinkingChoice(currentDialog?.llm_setting?.thinking) === 'enabled',
  };
}
