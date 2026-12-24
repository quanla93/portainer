import { RoleService } from './role.service';

describe('RoleService', () => {
  it('returns the four built-in roles, without Operator', () => {
    const roles = RoleService()
      .roles()
      .map(({ ID, Name, Description }) => ({ ID, Name, Description }));

    expect(roles).toHaveLength(4);
    expect(roles).toEqual(
      expect.arrayContaining([
        { ID: 1, Name: 'Environment administrator', Description: 'Currently same access as Standard user' },
        { ID: 2, Name: 'Helpdesk', Description: 'Read-only access of assigned resources' },
        { ID: 3, Name: 'Standard user', Description: 'Full control of assigned resources in an environment' },
        { ID: 4, Name: 'Read-only user', Description: 'Read-only access of assigned resources in an environment' },
      ])
    );
  });
});
