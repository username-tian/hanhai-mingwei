import { render, screen } from '@testing-library/react';
import { TooltipProvider } from '@/components/ui/tooltip';
import { mockReviewState } from '../dialog-review-state.mock';
import { ResourceSharingDialog } from '../resource-sharing-dialog';

// A team as the team list gives it, reduced to what the dialog reads. The
// shape is written out: a type imported into a file that calls jest.mock
// breaks the transform.
type ListedTeam = {
  tenant_id: string;
  nickname: string;
  email: string;
};

let mockTenants: ListedTeam[] = [];

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('@/hooks/use-sharing-request', () => ({
  useResourceAccess: () => ({
    data: mockReviewState.review,
    isPending: false,
    isError: mockReviewState.error,
    refetch: mockReviewState.refetch,
  }),
  useTransferDataset: () => ({ transferDataset: async () => ({ code: 0 }), loading: false }),
}));

jest.mock('@/hooks/use-user-setting-request', () => ({
  useListTenant: () => ({ data: mockTenants }),
}));

jest.mock('../publication-section', () => ({
  PublicationSection: () => <div data-testid="publication-section" />,
  PublicationFacts: () => null,
}));

// Stands in for the grants and only shows the team they go by.
function mockGrantSection(props: { resourceTenantId?: string }) {
  return (
    <div
      data-testid="grant-section"
      data-resource-team={props.resourceTenantId}
    />
  );
}

jest.mock('../grant-section', () => ({ GrantSection: mockGrantSection }));

function renderDialog() {
  return render(
    <TooltipProvider>
      <ResourceSharingDialog
        kind="dataset"
        id="kb-1"
        open
        onOpenChange={jest.fn()}
      />
    </TooltipProvider>,
  );
}

describe('ResourceSharingDialog', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    mockReviewState.review = {
      kind: 'dataset',
      id: 'kb-1',
      title: 'Quarterly reports',
      publication: null,
      grants: [],
      manager: true,
      my_access: { source: 'owner', operations: [] },
    };
    mockReviewState.error = false;
    mockTenants = [];
  });

  it('gives the creator the publication and grant sections', () => {
    renderDialog();

    expect(screen.getByText('Quarterly reports')).toBeInTheDocument();
    expect(screen.getByTestId('publication-section')).toBeInTheDocument();
    expect(screen.getByTestId('grant-section')).toBeInTheDocument();
    expect(screen.queryByText('sharing.whyVisible')).not.toBeInTheDocument();
  });

  it('explains why a non-manager can see the resource and hides management', () => {
    mockReviewState.review = {
      ...mockReviewState.review!,
      manager: false,
      my_access: { source: 'publication', operations: ['read'] },
    };
    renderDialog();

    expect(screen.getByText('sharing.whyVisible')).toBeInTheDocument();
    expect(
      screen.getByText('sharing.accessSource.publication'),
    ).toBeInTheDocument();
    expect(screen.queryByTestId('publication-section')).not.toBeInTheDocument();
    expect(screen.queryByTestId('grant-section')).not.toBeInTheDocument();
  });

  it('lets a team admin manage grants without offering publication', () => {
    mockReviewState.review = {
      ...mockReviewState.review!,
      manager: true,
      my_access: { source: 'tenant_admin', operations: ['read'] },
    };
    renderDialog();

    expect(screen.getByTestId('grant-section')).toBeInTheDocument();
    expect(screen.queryByTestId('publication-section')).not.toBeInTheDocument();
  });

  it('offers a retry instead of sections when the review fails to load', () => {
    mockReviewState.review = undefined;
    mockReviewState.error = true;
    renderDialog();

    expect(screen.getByText('sharing.loadFailed')).toBeInTheDocument();
    expect(screen.queryByTestId('grant-section')).not.toBeInTheDocument();
  });

  it('names the team the resource belongs to and lets grants go by it', () => {
    mockReviewState.review = {
      ...mockReviewState.review!,
      tenant_id: 'team-a',
    };
    mockTenants = [
      { tenant_id: 'team-a', nickname: 'Team A', email: 'owner@example.com' },
      { tenant_id: 'team-b', nickname: 'Team B', email: 'other@example.com' },
    ];
    renderDialog();

    expect(screen.getByTestId('sharing-status-section')).toHaveTextContent(
      'sharing.owningTeam: Team A',
    );
    expect(screen.getByText('Team A')).toBeInTheDocument();
    expect(screen.getByTestId('grant-section')).toHaveAttribute(
      'data-resource-team',
      'team-a',
    );
  });

  it('names a team the caller is not in by its id', () => {
    mockReviewState.review = {
      ...mockReviewState.review!,
      tenant_id: 'team-far',
      manager: false,
    };
    renderDialog();

    expect(screen.getByText('team-far')).toBeInTheDocument();
  });

  it('says nothing about a team while the review names none', () => {
    renderDialog();

    expect(screen.getByTestId('sharing-status-section')).not.toHaveTextContent(
      'sharing.owningTeam',
    );
    expect(screen.getByTestId('grant-section')).not.toHaveAttribute(
      'data-resource-team',
    );
  });

  // The review carries the publication under "publication". Read any other
  // way, a resource under review, published or rejected shows as private.
  it.each([
    ['pending_public', 'sharing.status.pendingPublic'],
    ['published_public', 'sharing.status.publishedPublic'],
    ['rejected', 'sharing.status.rejected'],
  ])('shows a publication with status %s as it is', (status, label) => {
    mockReviewState.review = {
      ...mockReviewState.review!,
      publication: {
        status,
        scope: 'public',
        applied_by_name: 'Applicant',
        review_comment: '',
      } as never,
    };
    renderDialog();

    const section = screen.getByTestId('sharing-status-section');
    expect(section).toHaveTextContent(label);
    expect(section).not.toHaveTextContent('sharing.status.private');
  });

  it('shows a resource with no publication as private', () => {
    renderDialog();

    expect(screen.getByTestId('sharing-status-section')).toHaveTextContent(
      'sharing.status.private',
    );
  });
});
