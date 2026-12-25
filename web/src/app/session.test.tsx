import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClientProvider } from '@tanstack/react-query'
import { StrictMode } from 'react'
import { createMemoryRouter } from 'react-router'
import { RouterProvider } from 'react-router/dom'
import { describe, expect, it, vi } from 'vitest'
import { createQueryClient } from '../api/queryClient'
import { features } from './features'
import { createRoutes } from './routes'

const account = () => Response.json({ email: 'ana@mail.example', emailVerified: true })
const failure = () => new Response('<html>', { status: 502 })

// The app with a session, over answers that the test changes.
function openApp(answers: Record<string, () => Response | Promise<Response>>) {
  vi.stubGlobal('fetch', async (request: Request) => {
    const answer = answers[`${request.method} ${new URL(request.url).pathname.replace('/api/v1', '')}`]
    return (await answer()).clone()
  })
  const client = createQueryClient()
  client.setDefaultOptions({ queries: { ...client.getDefaultOptions().queries, retryDelay: 0 } })
  const router = createMemoryRouter(createRoutes(features), { initialEntries: ['/account'] })
  render(
    <StrictMode>
      <QueryClientProvider client={client}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </StrictMode>,
  )
  return { client, router }
}

const heading = () => screen.findByRole('heading', { level: 1, name: 'Account' })
const button = (name: string) => screen.getByRole('button', { name })

describe('AC-WEB-06 (partial): an error of the session that was solved', () => {
  it('does not come back while the session is read again', async () => {
    const answers = { 'GET /account': failure as () => Response | Promise<Response> }
    const { client } = openApp(answers)
    await screen.findByRole('alert')
    answers['GET /account'] = account
    await userEvent.click(button('Try again'))
    await heading()

    // What another tab does: the session is read again from nothing.
    let answer!: (response: Response) => void
    const slow = new Promise<Response>((resolve) => (answer = resolve))
    answers['GET /account'] = () => slow
    void client.resetQueries()

    expect(await screen.findByText('Loading your account…')).toBeDefined()
    expect(screen.queryByRole('alert')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull()
    answer(account())
    await heading()
  })
})

describe('AC-WEB-01: the toast of a failed logout', () => {
  it('does not come back with the Back button', async () => {
    const { router } = openApp({ 'GET /account': account, 'POST /auth/logout': failure })
    await heading()
    await userEvent.click(button('Log out'))
    await screen.findByText('Could not log out. You are still logged in.')

    await router.navigate('/')
    await waitFor(() => expect(screen.queryByText(/Could not log out/)).toBeNull())
    await router.navigate(-1)

    await heading()
    expect(router.state.location.pathname).toBe('/account')
    expect(screen.queryByText(/Could not log out/)).toBeNull()
  })
})
