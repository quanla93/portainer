import { RoleService } from '@/portainer/rbac/services/role.service';

const { registered } = vi.hoisted(() => {
  const registered = {};
  const module = {
    controller: () => module,
    factory(name, definition) {
      registered[name] = definition;
      return module;
    },
  };
  // accessService.js relies on the global angular object
  globalThis.angular = { module: () => module };
  return { registered };
});

vi.mock('angular', () => ({ default: globalThis.angular }));

import PorAccessManagementController from './porAccessManagementController';
import '@/portainer/services/api/accessService';

const users = [
  { Id: 1, Username: 'alice' },
  { Id: 2, Username: 'bob' },
  { Id: 3, Username: 'carol' },
  { Id: 4, Username: 'dave' },
];
const teams = [{ Id: 1, Name: 'devs' }];

function buildAccessService() {
  const $q = {
    async all({ users, teams }) {
      return { users: await users, teams: await teams };
    },
    defer() {
      const deferred = {};
      deferred.promise = new Promise((resolve, reject) => Object.assign(deferred, { resolve, reject }));
      return deferred;
    },
  };
  const factory = registered.AccessService.at(-1);

  return factory($q, (fn, ...args) => fn(...args), { users: async () => users }, { teams: async () => teams });
}

async function setup({ entity = {}, inheritFrom, entityType = 'endpoint' } = {}) {
  const payloads = [];
  const Notifications = { error: vi.fn() };
  const controller = new PorAccessManagementController({ $evalAsync: (fn) => fn() }, { go: vi.fn() }, Notifications, buildAccessService(), RoleService());
  Object.assign(controller, {
    accessControlledEntity: entity,
    inheritFrom,
    entityType,
    updateAccess: vi.fn(async () => {
      payloads.push(structuredClone(entity));
    }),
  });

  await controller.$onInit();
  expect(Notifications.error).not.toHaveBeenCalled();

  return { controller, payloads };
}

function getRow(controller, name) {
  return controller.authorizedUsersAndTeams.find((access) => access.Name === name);
}

function withRole(access, Id) {
  return { ...access, Role: { Id, Name: '' } };
}

describe('porAccessManagementController', () => {
  describe('create access', () => {
    it('selects the standard user role by default', async () => {
      const { controller } = await setup();

      expect(controller.formValues.selectedRole.ID).toBe(3);
    });

    it.each([1, 2, 3, 4])('saves the selected role %i for users and teams', async (roleId) => {
      const { controller, payloads } = await setup({ entity: { UserAccessPolicies: { 2: { RoleId: 0 } } } });
      controller.formValues.selectedRole = controller.roles.find((role) => role.ID === roleId);
      controller.onChangeUsersAndTeams(controller.availableUsersAndTeams.filter(({ Name }) => ['alice', 'devs'].includes(Name)));

      await controller.authorizeAccess();

      expect(payloads).toEqual([
        {
          UserAccessPolicies: { 1: { RoleId: roleId }, 2: { RoleId: 0 } },
          TeamAccessPolicies: { 1: { RoleId: roleId } },
        },
      ]);
    });

    it('always saves role 0 for a registry', async () => {
      const { controller, payloads } = await setup({ entityType: 'registry' });
      controller.onChangeUsersAndTeams(controller.availableUsersAndTeams.filter(({ Name }) => ['alice', 'devs'].includes(Name)));

      await controller.authorizeAccess();

      expect(payloads).toEqual([{ UserAccessPolicies: { 1: { RoleId: 0 } }, TeamAccessPolicies: { 1: { RoleId: 0 } } }]);
    });
  });

  describe('existing access', () => {
    const entity = () => ({ UserAccessPolicies: { 1: { RoleId: 0 }, 2: { RoleId: 4 }, 3: { RoleId: 5 } }, TeamAccessPolicies: { 1: { RoleId: 1 } } });
    const inheritFrom = () => ({ UserAccessPolicies: { 2: { RoleId: 3 }, 4: { RoleId: 2 } } });

    it('shows default, known, unknown and inherited roles', async () => {
      const { controller } = await setup({ entity: entity(), inheritFrom: inheritFrom() });

      expect(getRow(controller, 'alice').Role).toEqual({ Id: 0, Name: 'Standard user (default)' });
      expect(getRow(controller, 'bob')).toMatchObject({ Override: true, Role: { Id: 4, Name: 'Read-only user' } });
      expect(getRow(controller, 'carol').Role).toEqual({ Id: 5, Name: 'Unsupported role (read-only)' });
      expect(getRow(controller, 'dave')).toMatchObject({ Inherited: true, Role: { Id: 2, Name: 'Helpdesk' } });
      expect(getRow(controller, 'devs').Role).toEqual({ Id: 1, Name: 'Environment administrator' });
    });

    it('saves the new role of a row without touching other or inherited rows', async () => {
      const { controller, payloads } = await setup({ entity: entity(), inheritFrom: inheritFrom() });

      await controller.updateAction([withRole(getRow(controller, 'bob'), 2)], []);

      expect(payloads).toEqual([
        {
          UserAccessPolicies: { 1: { RoleId: 0 }, 2: { RoleId: 2 }, 3: { RoleId: 5 } },
          TeamAccessPolicies: { 1: { RoleId: 1 } },
        },
      ]);
    });

    it('does not carry an earlier unsaved change into the next save', async () => {
      const { controller, payloads } = await setup({ entity: entity() });

      // updateAccess never rejects: views notify the error and stay on the page
      await controller.updateAction([withRole(getRow(controller, 'alice'), 4)], []);
      await controller.unauthorizeAccess([getRow(controller, 'carol')]);
      await controller.updateAction([], [withRole(getRow(controller, 'devs'), 3)]);

      expect(payloads[2]).toEqual({ ...entity(), TeamAccessPolicies: { 1: { RoleId: 3 } } });
    });
  });
});
