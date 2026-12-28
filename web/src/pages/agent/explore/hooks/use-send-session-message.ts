import { useSetModalState } from '@/hooks/common-hooks';
import {
  useCreateAgentSession,
  useFetchAgent,
} from '@/hooks/use-agent-request';
import { IAgentLogResponse } from '@/interfaces/database/agent';
import { useSendAgentMessage } from '@/pages/agent/chat/use-send-agent-message';
import { buildBeginInputListFromObject } from '@/pages/agent/form/begin-form/utils';
import { BeginQuery } from '@/pages/agent/interface';
import { get, isEmpty } from 'lodash';
import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { useParams } from 'react-router';
import { BeginId, NodeMap, Operator } from '../../constant';
import { useExploreUrlParams } from './use-explore-url-params';

const EmptyBeginInputs: BeginQuery[] = [];

export const useSendSessionMessage = (
  session?: IAgentLogResponse,
  {
    draftOwner,
    kbIds,
    llmId,
    onForeignSettled,
    onForeignFailure,
  }: {
    draftOwner?: string | null;
    kbIds?: string[];
    llmId?: string;
    onForeignSettled?: (sessionId: string) => void;
    onForeignFailure?: (sessionId: string, question: string) => void;
  } = {},
) => {
  const { setSessionId, sessionId, isNew } = useExploreUrlParams();

  const {
    data: canvasInfo,
    refetch: refreshHomeModel,
    loading: checkingHomeModel,
  } = useFetchAgent();

  const { id: canvasId } = useParams();

  const { createAgentSession } = useCreateAgentSession();

  const pendingCreation = useRef<symbol>();
  // A response belongs to the visit that started it, even on A -> B -> A.
  useLayoutEffect(
    () => () => {
      pendingCreation.current = undefined;
    },
    [canvasId, sessionId, isNew, draftOwner],
  );

  const [beginParameters, setBeginParameters] = useState<{
    sessionId?: string;
    inputs: BeginQuery[];
  }>();
  const beginParams =
    beginParameters && beginParameters.sessionId === sessionId
      ? beginParameters.inputs
      : EmptyBeginInputs;

  const activeSession =
    sessionId && session?.id === sessionId ? session : undefined;
  const workflow = activeSession?.agent_version_id
    ? activeSession.dsl
    : (canvasInfo?.dsl ?? activeSession?.dsl);
  const beginNode = workflow?.graph?.nodes?.find((node) => node.id === BeginId);
  // Model the canvas answers with by default. The home assistant lets the
  // page override it for the current visit only.
  const agentNode = workflow?.graph?.nodes?.find(
    (node) => node.type === NodeMap[Operator.Agent],
  );
  // A session may still carry a snapshot from before the team's model changed.
  const homeModel = canvasInfo?.home_model;
  const defaultLlmId: string = homeModel
    ? homeModel.state === 'configured'
      ? (homeModel.reference ?? '')
      : ''
    : get(agentNode, 'data.form.llm_id', '');
  const prologue = get(beginNode, 'data.form.enablePrologue')
    ? get(beginNode, 'data.form.prologue')
    : undefined;

  const {
    visible: parameterDialogVisible,
    hideModal: hideParameterDialog,
    showModal: showParameterDialog,
  } = useSetModalState();

  const beginInputs = useMemo(
    () => buildBeginInputListFromObject(get(beginNode, 'data.form.inputs', {})),
    [beginNode],
  );

  const {
    setDerivedMessages,
    addPrologue,
    derivedMessages,
    handlePressEnter: handleSendPressEnter,
    value,
    ...chatLogic
  } = useSendAgentMessage({
    beginParams,
    // Gate streamed output so a stream started in another session never
    // renders into the session the user switched to.
    activeSessionId: sessionId ?? '',
    kbIds,
    llmId,
    onForeignSettled,
    onForeignFailure,
  });

  const handleParametersOk = useCallback(
    (inputs: BeginQuery[]) => {
      setBeginParameters({ sessionId, inputs });
      hideParameterDialog();
    },
    [hideParameterDialog, sessionId],
  );

  const shouldShowParameterDialog = useCallback(() => {
    if (beginInputs.length > 0 && beginParams.length === 0) {
      showParameterDialog();
    }
  }, [beginInputs, beginParams, showParameterDialog]);

  // Resolves to false when the message was not sent, e.g. the session
  // created for it could not be created.
  const handlePressEnter = useCallback(async (
    onCreated?: (id: string) => void,
  ): Promise<boolean> => {
    if (pendingCreation.current) {
      return false;
    }

    if (
      prologue &&
      isEmpty(sessionId) &&
      !isNew &&
      derivedMessages.length === 0
    ) {
      addPrologue(prologue);
    }

    let exploreSessionId = sessionId;

    if (isEmpty(sessionId) && canvasId) {
      const ticket = Symbol();
      pendingCreation.current = ticket;
      try {
        const sessionName = value?.trim() || 'New Session';
        const result = await createAgentSession({
          id: canvasId,
          name: sessionName,
        });

        if (pendingCreation.current !== ticket) return false;
        if (!result?.id) {
          pendingCreation.current = undefined;
          return false;
        }
        exploreSessionId = result.id;
        onCreated?.(result.id);

        setBeginParameters({ sessionId: result.id, inputs: beginParams });
        setSessionId(result.id, false);
      } catch (error) {
        if (pendingCreation.current !== ticket) return false;
        pendingCreation.current = undefined;
        console.error('Failed to create session:', error);
        return false;
      }
    }

    return handleSendPressEnter?.({ exploreSessionId }) ?? false;
  }, [
    addPrologue,
    beginParams,
    canvasId,
    createAgentSession,
    derivedMessages.length,
    handleSendPressEnter,
    isNew,
    prologue,
    sessionId,
    setSessionId,
    value,
  ]);

  useEffect(() => {
    if (isNew && isEmpty(sessionId)) {
      setDerivedMessages([]);
    }
  }, [isNew, sessionId, setDerivedMessages]);

  useEffect(() => {
    if (prologue && isNew && isEmpty(sessionId)) {
      addPrologue(prologue);
    }
  }, [addPrologue, isNew, prologue, sessionId]);

  return {
    ...chatLogic,
    value,
    derivedMessages,
    handlePressEnter,
    defaultLlmId,
    refreshHomeModel,
    checkingHomeModel,
    canvasInfo,
    parameterDialogVisible,
    handleParametersOk,
    beginInputs,
    shouldShowParameterDialog,
    setDerivedMessages,
  };
};
