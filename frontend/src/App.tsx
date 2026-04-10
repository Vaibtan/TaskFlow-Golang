import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { Navigate, Outlet, Route, BrowserRouter as Router, Routes } from 'react-router-dom'

import { ThemeProvider } from './app/theme'
import { Layout } from './components/Layout'
import { AuthPage } from './features/auth/AuthPage'
import { SessionProvider, useSession } from './features/auth/session'
import { ProjectDetailPage } from './features/projects/ProjectDetailPage'
import { ProjectsPage } from './features/projects/ProjectsPage'

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 10_000,
      retry: 1,
    },
  },
})

function ProtectedRoute() {
  const { token, isReady } = useSession()

  if (!isReady) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-[var(--bg)]">
        <div className="rounded-full border border-[var(--border)] bg-[var(--surface)] px-4 py-2 text-sm text-[var(--text-muted)]">
          Restoring session...
        </div>
      </div>
    )
  }

  if (!token) {
    return <Navigate to="/login" replace />
  }

  return (
    <Layout>
      <Outlet />
    </Layout>
  )
}

function PublicOnlyRoute({ mode }: { mode: 'login' | 'register' }) {
  const { token, isReady } = useSession()
  if (!isReady) {
    return null
  }
  if (token) {
    return <Navigate to="/projects" replace />
  }
  return <AuthPage mode={mode} />
}

export default function App() {
  return (
    <ThemeProvider>
      <SessionProvider>
        <QueryClientProvider client={queryClient}>
          <Router>
            <Routes>
              <Route path="/" element={<Navigate to="/projects" replace />} />
              <Route path="/login" element={<PublicOnlyRoute mode="login" />} />
              <Route path="/register" element={<PublicOnlyRoute mode="register" />} />
              <Route element={<ProtectedRoute />}>
                <Route path="/projects" element={<ProjectsPage />} />
                <Route path="/projects/:projectId" element={<ProjectDetailPage />} />
              </Route>
              <Route path="*" element={<Navigate to="/projects" replace />} />
            </Routes>
          </Router>
        </QueryClientProvider>
      </SessionProvider>
    </ThemeProvider>
  )
}
