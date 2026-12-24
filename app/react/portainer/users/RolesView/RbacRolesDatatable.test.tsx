import { render, screen } from '@testing-library/react';

import { withTestRouter } from '@/react/test-utils/withRouter';
import { RoleService } from '@/portainer/rbac/services/role.service';
import { init } from '@/react/portainer/feature-flags/feature-flags.service';
import { Edition } from '@/react/portainer/feature-flags/enums';

import { RbacRolesDatatable } from './RbacRolesDatatable';

test('lists the roles without Operator or a Business Edition indicator', async () => {
  await init(Edition.CE);
  const Wrapped = withTestRouter(RbacRolesDatatable);
  const dataset = RoleService()
    .roles()
    .map(({ ID, Name, Description }, index) => ({
      Id: ID,
      Name,
      Description,
      Authorizations: {},
      Priority: index,
    }));
  render(<Wrapped dataset={dataset} />);

  expect(screen.getByText('Environment administrator')).toBeVisible();
  expect(screen.getByText('Helpdesk')).toBeVisible();
  expect(screen.getByText('Standard user')).toBeVisible();
  expect(screen.getByText('Read-only user')).toBeVisible();
  expect(screen.queryByText('Operator')).not.toBeInTheDocument();
  expect(screen.queryByText('Business Feature')).not.toBeInTheDocument();
  expect(screen.getAllByRole('columnheader')).toHaveLength(2);
});
