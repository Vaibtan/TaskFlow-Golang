import { type ReactNode, useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { z } from 'zod'

import { ApiError } from '../../lib/api'
import { useSession } from './session'

const loginSchema = z.object({
  email: z.email('Enter a valid email'),
  password: z.string().min(8, 'Password must be at least 8 characters'),
})

const registerSchema = loginSchema.extend({
  name: z.string().min(2, 'Name must be at least 2 characters'),
})

type AuthPageProps = {
  mode: 'login' | 'register'
}

export function AuthPage({ mode }: AuthPageProps) {
  const navigate = useNavigate()
  const { login, register } = useSession()
  const [serverError, setServerError] = useState<string | null>(null)
  const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({})
  const [formValues, setFormValues] = useState({ name: '', email: '', password: '' })
  const [isSubmitting, setIsSubmitting] = useState(false)
  const isLogin = mode === 'login'

  async function onSubmit(values: { name: string; email: string; password: string }) {
    setServerError(null)
    setFieldErrors({})
    setIsSubmitting(true)

    if (isLogin) {
      const result = loginSchema.safeParse({ email: values.email, password: values.password })
      if (!result.success) {
        const nextErrors = result.error.flatten().fieldErrors
        setFieldErrors({
          email: nextErrors.email?.[0] ?? '',
          password: nextErrors.password?.[0] ?? '',
        })
        setIsSubmitting(false)
        return
      }
    } else {
      const result = registerSchema.safeParse(values)
      if (!result.success) {
        const nextErrors = result.error.flatten().fieldErrors
        setFieldErrors({
          name: nextErrors.name?.[0] ?? '',
          email: nextErrors.email?.[0] ?? '',
          password: nextErrors.password?.[0] ?? '',
        })
        setIsSubmitting(false)
        return
      }
    }

    try {
      if (mode === 'login') {
        await login(values.email, values.password)
      } else {
        await register(values.name, values.email, values.password)
      }
      navigate('/projects')
    } catch (error) {
      if (error instanceof ApiError) {
        setServerError(error.message)
        if (error.fields) {
          setFieldErrors(error.fields)
        }
      } else {
        setServerError('Something went wrong. Please retry.')
      }
      setIsSubmitting(false)
      return
    }

    setIsSubmitting(false)
  }
  return (
    <div className="relative min-h-screen overflow-hidden bg-[var(--bg)] px-4 py-10 text-[var(--text)]">
      <div className="absolute inset-0 bg-[radial-gradient(circle_at_top_left,_rgba(245,158,11,0.16),_transparent_35%),radial-gradient(circle_at_bottom_right,_rgba(14,165,233,0.18),_transparent_32%)]" />
      <div className="relative mx-auto grid min-h-[calc(100vh-5rem)] max-w-6xl gap-8 lg:grid-cols-[1.15fr_0.85fr]">
        <section className="flex items-center">
          <div className="rounded-[36px] border border-[var(--border)] bg-[var(--surface)] p-8 shadow-2xl shadow-slate-950/8 sm:p-10">
            <p className="mb-4 inline-flex rounded-full bg-[var(--accent-soft)] px-3 py-1 text-sm text-[var(--text-strong)]">
              Reliable task execution for small teams
            </p>
            <h1 className="font-display text-4xl font-semibold tracking-tight text-[var(--text-strong)] sm:text-6xl">
              Ship with less workflow fog.
            </h1>
            <p className="mt-5 max-w-xl text-base leading-7 text-[var(--text-muted)] sm:text-lg">
              TaskFlow keeps project ownership, task visibility, and execution state tight enough to
              review and calm enough to use. Sign in with the seeded account or register a new user
              to start moving work.
            </p>
            <div className="mt-8 grid gap-3 sm:grid-cols-3">
              <InfoPill label="JWT auth" value="24h access token" />
              <InfoPill label="Task board" value="Status-first workflow" />
              <InfoPill label="Docker review" value="One-command startup" />
            </div>
          </div>
        </section>

        <section className="flex items-center justify-center">
          <div className="w-full max-w-md rounded-[32px] border border-[var(--border)] bg-[var(--surface)] p-6 shadow-2xl shadow-slate-950/12 sm:p-8">
            <h2 className="font-display text-3xl font-semibold text-[var(--text-strong)]">
              {isLogin ? 'Welcome back' : 'Create your account'}
            </h2>
            <p className="mt-2 text-sm text-[var(--text-muted)]">
              {isLogin
                ? 'Use the seeded credentials or your own registered account.'
                : 'Registration logs you in immediately and persists the session.'}
            </p>

            {serverError ? (
              <div className="mt-4 rounded-2xl border border-rose-300/40 bg-rose-500/10 px-4 py-3 text-sm text-rose-200">
                {serverError}
              </div>
            ) : null}

            <form
              className="mt-6 space-y-4"
              onSubmit={(event) => {
                event.preventDefault()
                void onSubmit(formValues)
              }}
            >
              {!isLogin ? (
                <Field
                  label="Name"
                  error={fieldErrors.name}
                  input={
                    <input
                      className="input"
                      placeholder="Jane Doe"
                      autoComplete="name"
                      value={formValues.name}
                      onChange={(event) =>
                        setFormValues((current) => ({ ...current, name: event.target.value }))
                      }
                    />
                  }
                />
              ) : null}
              <Field
                label="Email"
                error={fieldErrors.email}
                input={
                  <input
                    className="input"
                    placeholder="jane@example.com"
                    autoComplete="email"
                    value={formValues.email}
                    onChange={(event) =>
                      setFormValues((current) => ({ ...current, email: event.target.value }))
                    }
                  />
                }
              />
              <Field
                label="Password"
                error={fieldErrors.password}
                input={
                  <input
                    className="input"
                    placeholder="password123"
                    type="password"
                    autoComplete={isLogin ? 'current-password' : 'new-password'}
                    value={formValues.password}
                    onChange={(event) =>
                      setFormValues((current) => ({ ...current, password: event.target.value }))
                    }
                  />
                }
              />

              <button type="submit" className="button-primary w-full" disabled={isSubmitting}>
                {isSubmitting
                  ? 'Working...'
                  : isLogin
                    ? 'Sign in'
                    : 'Create account'}
              </button>
            </form>

            {isLogin ? (
              <div className="mt-6 rounded-[24px] border border-[var(--border)] bg-[var(--panel)] px-4 py-3 text-sm text-[var(--text-muted)]">
                <div className="font-medium text-[var(--text-strong)]">Seeded reviewer account</div>
                <div>Email: test@example.com</div>
                <div>Password: password123</div>
              </div>
            ) : null}

            <p className="mt-6 text-sm text-[var(--text-muted)]">
              {isLogin ? 'Need an account?' : 'Already have an account?'}{' '}
              <Link
                className="font-medium text-[var(--text-strong)] underline decoration-[var(--accent)] underline-offset-4"
                to={isLogin ? '/register' : '/login'}
              >
                {isLogin ? 'Register here' : 'Login here'}
              </Link>
            </p>
          </div>
        </section>
      </div>
    </div>
  )
}

function Field({
  label,
  error,
  input,
}: {
  label: string
  error?: string
  input: ReactNode
}) {
  return (
    <label className="block">
      <span className="mb-2 block text-sm font-medium text-[var(--text-strong)]">{label}</span>
      {input}
      {error ? <span className="mt-2 block text-sm text-rose-300">{error}</span> : null}
    </label>
  )
}

function InfoPill({ label, value }: { label: string; value: string }) {
  return (
    <div className="rounded-[24px] border border-[var(--border)] bg-[var(--panel)] px-4 py-4">
      <div className="text-xs uppercase tracking-[0.2em] text-[var(--text-muted)]">{label}</div>
      <div className="mt-2 text-sm font-medium text-[var(--text-strong)]">{value}</div>
    </div>
  )
}
