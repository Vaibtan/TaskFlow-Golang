import { render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import App from '../App'

describe('App routing', () => {
  beforeEach(() => {
    localStorage.clear()
    vi.restoreAllMocks()
  })

  it('redirects unauthenticated users to the login screen', async () => {
    window.history.replaceState({}, '', '/projects')

    render(<App />)

    expect(await screen.findByText('Welcome back')).toBeInTheDocument()
    expect(screen.getByText('Seeded reviewer account')).toBeInTheDocument()
  })

  it('loads the projects page for an authenticated session', async () => {
    localStorage.setItem(
      'taskflow.session',
      JSON.stringify({
        token: 'token',
        user: { id: 'user-1', name: 'Test User', email: 'test@example.com' },
      }),
    )

    vi.stubGlobal(
      'fetch',
      vi.fn(async () =>
        new Response(
          JSON.stringify({
            projects: [],
            meta: { page: 1, limit: 12, total: 0 },
          }),
          {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          },
        ),
      ),
    )

    window.history.replaceState({}, '', '/projects')

    render(<App />)

    expect(await screen.findByText('Accessible projects')).toBeInTheDocument()
    await waitFor(() =>
      expect(screen.getByText('No projects yet. Create one to start assigning work.')).toBeInTheDocument(),
    )
  })
})
