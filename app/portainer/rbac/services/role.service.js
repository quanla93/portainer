import { RoleViewModel, RoleTypes } from '../models/role';

export function RoleService() {
  const rolesData = [
    new RoleViewModel(RoleTypes.ENDPOINT_ADMIN, 'Environment administrator', 'Currently same access as Standard user', []),
    new RoleViewModel(RoleTypes.HELPDESK, 'Helpdesk', 'Read-only access of assigned resources', []),
    new RoleViewModel(RoleTypes.READ_ONLY, 'Read-only user', 'Read-only access of assigned resources in an environment', []),
    new RoleViewModel(RoleTypes.STANDARD, 'Standard user', 'Full control of assigned resources in an environment', []),
  ];

  return {
    roles,
  };

  function roles() {
    return rolesData;
  }
}
