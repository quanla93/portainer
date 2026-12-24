import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';

import { withTestQueryProvider } from '@/react/test-utils/withTestQuery';
import { withTestRouter } from '@/react/test-utils/withRouter';
import { withUserProvider } from '@/react/test-utils/withUserProvider';
import { server } from '@/setup-tests/server';

import { SourceDetail } from '../../../queries/useSource';

import { SettingsForm } from './SettingsForm';

const passwordError =
  'Enter the password again to change the URL or to skip TLS verification';

function renderForm({ withAuth = true } = {}) {
  const requests: Array<{ path: string; body: unknown }> = [];

  async function record({ request }: { request: Request }) {
    requests.push({
      path: new URL(request.url).pathname,
      body: await request.json(),
    });
    return HttpResponse.json({ success: true });
  }

  server.use(
    http.put('/api/gitops/sources/1', record),
    http.post('/api/gitops/sources/1/test', record)
  );

  const source = {
    id: 1,
    name: 'my-source',
    url: 'https://github.com/org/repo',
    connection: {
      tlsSkipVerify: false,
      authentication: withAuth ? { username: 'alice' } : undefined,
    },
  } as SourceDetail;

  const Wrapped = withUserProvider(
    withTestQueryProvider(
      withTestRouter(() => <SettingsForm source={source} onCancel={() => {}} />)
    )
  );
  render(<Wrapped />);

  return requests;
}

async function changeUrl(url: string) {
  const input = await screen.findByLabelText(/Repository URL/);
  await userEvent.clear(input);
  await userEvent.type(input, url);
}

describe('SettingsForm password', () => {
  it('asks for the password when the URL changes, then sends it', async () => {
    const requests = renderForm();
    const url = 'https://git.example.com/org/repo';

    await changeUrl(url);

    expect(await screen.findByText(passwordError)).toBeVisible();
    const save = screen.getByRole('button', { name: 'Save Changes' });
    expect(save).toBeDisabled();

    await userEvent.type(
      screen.getByLabelText(/Personal Access Token/),
      'new-secret'
    );

    await waitFor(() => expect(save).toBeEnabled());
    expect(screen.queryByText(passwordError)).not.toBeInTheDocument();

    await userEvent.click(
      screen.getByRole('button', { name: 'Test connection' })
    );
    await waitFor(() => expect(requests).toHaveLength(1));
    await userEvent.click(save);
    await waitFor(() => expect(requests).toHaveLength(2));

    const body = { url, authentication: { password: 'new-secret' } };
    expect(requests).toEqual([
      { path: '/api/gitops/sources/1/test', body },
      { path: '/api/gitops/sources/1', body },
    ]);
  });

  it('asks for the password when TLS verification is turned off', async () => {
    renderForm();

    await userEvent.click(
      await screen.findByLabelText(/Skip TLS verification/)
    );

    expect(await screen.findByText(passwordError)).toBeVisible();
  });

  it('does not ask for the password when only the name changes', async () => {
    renderForm();

    await userEvent.type(await screen.findByLabelText(/^Name/), '-2');

    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Save Changes' })).toBeEnabled()
    );
    expect(screen.queryByText(passwordError)).not.toBeInTheDocument();
  });

  it('does not ask for a password when the source has none', async () => {
    renderForm({ withAuth: false });

    await changeUrl('https://git.example.com/org/repo');

    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Save Changes' })).toBeEnabled()
    );
  });
});
