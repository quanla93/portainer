import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { vi } from 'vitest';

import { withTestRouter } from '@/react/test-utils/withRouter';
import { withTestQueryProvider } from '@/react/test-utils/withTestQuery';
import { server } from '@/setup-tests/server';

import { AccessDatatable } from './AccessDatatable';
import { Access } from './types';

vi.mock('@/react/portainer/feature-flags/feature-flags.service', () => ({
  isBE: true,
}));

function createMockAccess(overrides: Partial<Access> = {}): Access {
  return {
    Id: 1,
    Name: 'Test User',
    Type: 'user',
    Role: { Id: 1, Name: 'Admin' },
    ...overrides,
  } as Access;
}

function renderComponent(
  props: Partial<Parameters<typeof AccessDatatable>[0]> = {}
) {
  const defaultProps = {
    tableKey: 'test-access-table',
    dataset: [],
    onRemove: vi.fn(),
    isUpdatingAccess: false,
    isLoading: false,
    onUpdate: vi.fn(),
  };

  const Wrapped = withTestQueryProvider(withTestRouter(AccessDatatable));
  return render(<Wrapped {...defaultProps} {...props} />);
}

describe('AccessDatatable', () => {
  describe('loading state', () => {
    it('should show loading state when isLoading is true', () => {
      renderComponent({
        isLoading: true,
        dataset: [],
      });

      expect(screen.getByLabelText('Access')).toBeVisible();
      // Datatable shows loading indicator when isLoading is true
      expect(screen.getByText('Loading...')).toBeVisible();
    });

    it('should not show loading state when isLoading is false', () => {
      renderComponent({
        isLoading: false,
        dataset: [createMockAccess()],
      });

      expect(screen.queryByText('Loading...')).not.toBeInTheDocument();
    });
  });

  describe('content display', () => {
    it('should display access data in the table', () => {
      const mockAccess = createMockAccess({ Name: 'John Doe' });
      renderComponent({
        isLoading: false,
        dataset: [mockAccess],
      });

      expect(screen.getByText('John Doe')).toBeVisible();
    });

    it('should display empty state when dataset is empty and not loading', () => {
      renderComponent({
        isLoading: false,
        dataset: [],
      });

      expect(screen.getByText('No items available.')).toBeVisible();
    });

    it('should render the datatable title', () => {
      renderComponent({
        isLoading: false,
        dataset: [],
      });

      expect(screen.getByText('Access')).toBeVisible();
    });
  });

  describe('inherited access', () => {
    it('should show inherited access warning when inheritFrom is true', () => {
      renderComponent({
        isLoading: false,
        dataset: [],
        inheritFrom: true,
      });

      // Multiple "Access tagged as" divs are rendered (one for inherited, one for override)
      const elements = screen.getAllByText(/Access tagged as/);
      expect(elements.length).toBeGreaterThan(0);
      expect(elements[0]).toBeVisible();
    });
  });

  describe('update functionality', () => {
    it('should render update button when isUpdateEnabled is true', () => {
      const mockAccess = createMockAccess();
      renderComponent({
        isLoading: false,
        isUpdateEnabled: true,
        showRoles: true,
        dataset: [mockAccess],
      });

      const updateButton = screen.getByRole('button', { name: /update/i });
      expect(updateButton).toBeVisible();
    });

    it('should disable update button when no roles are changed', () => {
      const mockAccess = createMockAccess();
      renderComponent({
        isLoading: false,
        isUpdateEnabled: true,
        showRoles: true,
        dataset: [mockAccess],
      });

      const updateButton = screen.getByRole('button', { name: /update/i });
      expect(updateButton).toBeDisabled();
    });

    it('should show "Updating..." text when isUpdatingAccess is true', () => {
      const mockAccess = createMockAccess();
      renderComponent({
        isLoading: false,
        isUpdatingAccess: true,
        isUpdateEnabled: true,
        showRoles: true,
        dataset: [mockAccess],
      });

      expect(screen.getByText('Updating...')).toBeVisible();
    });

    it('should show warning text when showWarning and isUpdateEnabled are true', () => {
      const mockAccess = createMockAccess();
      renderComponent({
        isLoading: false,
        isUpdateEnabled: true,
        showWarning: true,
        dataset: [mockAccess],
      });

      expect(screen.getByText(/logout and login/i)).toBeVisible();
    });
  });

  describe('role update', () => {
    beforeEach(() => {
      server.use(
        http.get('/api/roles', () =>
          HttpResponse.json([
            { Id: 1, Name: 'Environment administrator' },
            { Id: 2, Name: 'Helpdesk' },
            { Id: 3, Name: 'Standard user' },
            { Id: 4, Name: 'Read-only user' },
          ])
        )
      );
    });

    function renderRoles(dataset: Array<Access>) {
      const onUpdate = vi.fn();
      renderComponent({
        dataset,
        onUpdate,
        isUpdateEnabled: true,
        showRoles: true,
        inheritFrom: true,
      });
      return onUpdate;
    }

    function getRow(name: string) {
      return within(screen.getByRole('row', { name: new RegExp(name) }));
    }

    it('should only send the edited row, with its new role', async () => {
      const user = userEvent.setup();
      const onUpdate = renderRoles([
        createMockAccess({ Role: { Id: 3, Name: 'Standard user' } }),
        createMockAccess({
          Id: 2,
          Name: 'Other User',
          Role: { Id: 4, Name: 'Read-only user' },
        }),
        createMockAccess({
          Name: 'Same ID Team',
          Type: 'team',
          Role: { Id: 1, Name: 'Environment administrator' },
        }),
      ]);

      await user.click(
        getRow('Test User').getByRole('button', { name: 'Edit' })
      );
      const select = await screen.findByRole('combobox', { name: 'Role' });
      expect(select).toHaveValue('3');
      await user.selectOptions(select, 'Read-only user');
      await user.click(screen.getByRole('button', { name: 'Update' }));

      expect(onUpdate).toHaveBeenCalledTimes(1);
      const [users, teams] = onUpdate.mock.calls[0];
      expect(users).toEqual([
        expect.objectContaining({
          Id: 1,
          Role: expect.objectContaining({ Id: 4 }),
        }),
      ]);
      expect(teams).toEqual([]);
    });

    it.each([
      { Id: 0, Name: 'Standard user (default)' },
      { Id: 5, Name: 'Unsupported role (read-only)' },
    ])(
      'should keep role $Id when editing without changing it',
      async (role) => {
        const user = userEvent.setup();
        const onUpdate = renderRoles([createMockAccess({ Role: role })]);

        expect(screen.getByText(role.Name)).toBeVisible();
        await user.click(screen.getByRole('button', { name: 'Edit' }));
        const select = await screen.findByRole('combobox', { name: 'Role' });
        expect(select).toHaveDisplayValue(role.Name);
        await user.click(screen.getByRole('button', { name: 'Update' }));

        expect(onUpdate.mock.calls[0][0]).toEqual([
          expect.objectContaining({
            Id: 1,
            Role: expect.objectContaining({ Id: role.Id }),
          }),
        ]);
      }
    );

    it('should not allow editing an inherited role', () => {
      renderRoles([
        createMockAccess({
          Inherited: true,
          Role: { Id: 4, Name: 'Read-only user' },
        }),
      ]);

      expect(screen.getByText('Read-only user')).toBeVisible();
      expect(
        screen.queryByRole('button', { name: 'Edit' })
      ).not.toBeInTheDocument();
    });
  });

  describe('isUpdatingAccess prop', () => {
    it('should show "Removing..." text on remove button when isUpdatingAccess is true', () => {
      const mockAccess = createMockAccess();
      renderComponent({
        isLoading: false,
        isUpdatingAccess: true,
        dataset: [mockAccess],
      });

      expect(screen.getByText('Removing...')).toBeVisible();
    });
  });
});
