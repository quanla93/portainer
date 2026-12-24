export function RoleViewModel(id, name, description, authorizations) {
  this.ID = id;
  this.Name = name;
  this.Description = description;
  this.Authorizations = authorizations;
}

export const RoleTypes = Object.freeze({
  UNSET: 0,
  ENDPOINT_ADMIN: 1,
  HELPDESK: 2,
  STANDARD: 3,
  READ_ONLY: 4,
});

/** Builds the role shown on an access row, keeping the stored ID even when it matches no role */
export function toAccessRole(roleId, roles) {
  const role = roles.find((role) => role.ID === roleId);
  if (role) {
    return { Id: role.ID, Name: role.Name };
  }

  if (!roleId) {
    return { Id: RoleTypes.UNSET, Name: 'Standard user (default)' };
  }

  return { Id: roleId, Name: 'Unsupported role (read-only)' };
}
