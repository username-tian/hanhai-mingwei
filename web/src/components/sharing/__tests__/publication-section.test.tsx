import { render, screen } from '@testing-library/react';
import * as sharing from '@/utils/sharing';
import { PublicationSection } from '../publication-section';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('@/hooks/use-sharing-request', () => ({
  useApplyPublication: () => ({ applyPublication: jest.fn(), loading: false }),
  useWithdrawPublication: () => ({
    withdrawPublication: jest.fn(),
    loading: false,
  }),
}));

// Stands in for the scope select and only shows what it offers.
function mockSelectWithSearch(props: {
  options: { value: string; label: string }[];
}) {
  return (
    <div data-testid="scope-select">
      {props.options.map((option) => (
        <span key={option.value}>{option.label}</span>
      ))}
    </div>
  );
}

jest.mock('@/components/originui/select-with-search', () => ({
  SelectWithSearch: mockSelectWithSearch,
}));

// Stands in for the confirmation and only shows what opens it.
jest.mock('@/components/confirm-delete-dialog', () => ({
  ConfirmDeleteDialog: ({ children }: { children: React.ReactNode }) => (
    <>{children}</>
  ),
}));

// An imported binding cannot also be a type in a file that has jest.mock.
function renderSection(state: import('@/utils/sharing').PublicationState) {
  return render(
    <PublicationSection kind="dataset" resourceId="kb-1" state={state} />,
  );
}

describe('PublicationSection', () => {
  it('offers the public team as an audience of a private resource', () => {
    renderSection(sharing.PublicationState.Private);

    expect(screen.getByTestId('sharing-apply')).toBeInTheDocument();
    const offered = screen.getByTestId('scope-select');
    // P0-2: 全局入口已下线（后端把 global 映射为 public）；普通资源给团队+公共两项。
    expect(offered).toHaveTextContent('sharing.publication.scopeTeam');
    expect(offered).toHaveTextContent('sharing.publication.scopePublic');
    expect(offered).not.toHaveTextContent('sharing.publication.scopeGlobal');
    expect(
      screen.getByText('sharing.publication.scopeTeamTip'),
    ).toBeInTheDocument();
    expect(screen.queryByTestId('sharing-withdraw')).not.toBeInTheDocument();
  });

  it('keeps a publication to the public team withdrawable for its creator', () => {
    renderSection(sharing.PublicationState.PublishedPublic);

    expect(
      screen.getByText('sharing.publication.publishedPublicNote'),
    ).toBeInTheDocument();
    expect(screen.getByTestId('sharing-withdraw')).toBeInTheDocument();
    expect(screen.queryByTestId('sharing-apply')).not.toBeInTheDocument();
  });

  it('freezes the content while the public team reviews', () => {
    renderSection(sharing.PublicationState.PendingPublic);

    expect(
      screen.getByText('sharing.publication.frozenNote'),
    ).toBeInTheDocument();
    expect(screen.getByTestId('sharing-withdraw')).toBeInTheDocument();
    expect(screen.queryByTestId('sharing-apply')).not.toBeInTheDocument();
  });

  it('offers the form again once an application is rejected', () => {
    renderSection(sharing.PublicationState.Rejected);

    expect(
      screen.getByText('sharing.publication.rejectedNote'),
    ).toBeInTheDocument();
    expect(screen.getByTestId('sharing-apply')).toBeInTheDocument();
  });
});
