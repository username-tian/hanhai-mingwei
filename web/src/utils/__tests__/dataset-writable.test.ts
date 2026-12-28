import { PublicationStatus } from '@/interfaces/database/sharing';
import { isDatasetWritable } from '../dataset-util';

describe('isDatasetWritable', () => {
  test('takes a dataset the user may edit', () => {
    expect(isDatasetWritable({ operator_permission: 8 })).toBe(true);
  });

  test.each([2, 3, 7])('allows a content editor with mask %s', (mask) => {
    expect(isDatasetWritable({ operator_permission: mask })).toBe(true);
  });

  test('does not offer a use-only library as a save destination', () => {
    expect(isDatasetWritable({ operator_permission: 1 })).toBe(false);
  });

  test('does not take a dataset the user may not edit', () => {
    expect(isDatasetWritable({ operator_permission: 0 })).toBe(false);
  });

  test('does not take a dataset whose content is under review or published', () => {
    expect(
      isDatasetWritable({
        operator_permission: 8,
        publication_status: PublicationStatus.PendingTeam,
      }),
    ).toBe(false);
    expect(
      isDatasetWritable({
        operator_permission: 8,
        publication_status: PublicationStatus.PublishedGlobal,
      }),
    ).toBe(false);
  });

  test('takes a dataset again once what was asked for it was refused', () => {
    expect(
      isDatasetWritable({
        operator_permission: 8,
        publication_status: PublicationStatus.Rejected,
      }),
    ).toBe(true);
  });
});
