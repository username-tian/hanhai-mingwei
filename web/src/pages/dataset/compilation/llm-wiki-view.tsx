import { GenerateType } from '@/constants/knowledge';
import {
  useGenerateStatus,
  useTraceRunData,
} from '@/hooks/use-dataset-generate';
import {
  ArtifactTopicKeys,
  useFetchArtifactTopicList,
  useFetchKnowledgeBaseConfiguration,
  useKnowledgeBaseId,
} from '@/hooks/use-knowledge-request';
import { useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';

import {
  CompilationViewLayout,
  CompilationViewProps,
} from './compilation-view-layout';
import { LeftPanelTab, ViewMode } from './constants';
import CompilationEmptyState from './empty-state';
import { useCompilationArtifact } from './hooks/use-compilation-artifact';
import { useRunEndEffect } from './hooks/use-run-end-effect';
import { CompilationLoadingCard } from './loading-card';
import { WikiLeftPanel } from './wiki-left-panel';
import { WikiDetailContent } from '@/ee/pages/dataset/compilation/wiki-detail-content';

export function LlmWikiView(viewProps: CompilationViewProps) {
  const [leftTab, setLeftTab] = useState<LeftPanelTab>(LeftPanelTab.Contents);
  const queryClient = useQueryClient();
  const knowledgeBaseId = useKnowledgeBaseId();
  useFetchKnowledgeBaseConfiguration();
  const { topics, loading: topicListLoading } = useFetchArtifactTopicList();
  const { selectedArtifact, handleSelectArtifact, clearSelectedArtifact } =
    useCompilationArtifact();

  const { data: artifactRunData, isError, refetch } = useTraceRunData(
    GenerateType.Artifact,
  );
  const { status: artifactStatus } = useGenerateStatus(artifactRunData);

  // 工单 K05: the run leaving Running (or the schedule completing) must
  // refresh the topic list — without a callback the page showed stale state
  // until a manual reload.
  useRunEndEffect(artifactStatus, () => {
    queryClient.invalidateQueries({
      queryKey: ArtifactTopicKeys.listByDataset(knowledgeBaseId ?? ''),
    });
  });

  const handleLeftTabChange = (value: string) => {
    setLeftTab(value as LeftPanelTab);
  };

  const isLoading = topicListLoading && topics.length === 0;
  const isEmpty = topics.length === 0 && !topicListLoading;

  if (isLoading) {
    return (
      <CompilationViewLayout {...viewProps}>
        <CompilationLoadingCard />
      </CompilationViewLayout>
    );
  }

  if (isEmpty) {
    return (
      <CompilationViewLayout {...viewProps}>
        <CompilationEmptyState
          type={ViewMode.LlmWiki}
          data={artifactRunData}
          queryError={isError}
          onRetryQuery={refetch}
        />
      </CompilationViewLayout>
    );
  }

  return (
    <CompilationViewLayout
      {...viewProps}
      defaultLeftSize={25}
      showRightPanel={Boolean(selectedArtifact)}
      navigation={
        <WikiLeftPanel
          tab={leftTab}
          onTabChange={handleLeftTabChange}
          selectedArtifact={selectedArtifact}
          onSelectArtifact={handleSelectArtifact}
          onClearArtifact={clearSelectedArtifact}
        />
      }
    >
      {selectedArtifact && (
        <WikiDetailContent
          selectedArtifact={selectedArtifact}
          onSelectArtifact={handleSelectArtifact}
        />
      )}
    </CompilationViewLayout>
  );
}
