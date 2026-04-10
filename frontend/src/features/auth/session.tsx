/* eslint-disable react-refresh/only-export-components */
import {
  createContext,
  type PropsWithChildren,
  useContext,
  useEffect,
  useState,
} from 'react'

import { api } from '../../lib/api'
import type { User } from '../../lib/types'

type Session = {
  token: string | null
  user: User | null
}

type SessionContextValue = Session & {
  isReady: boolean
  login: (email: string, password: string) => Promise<void>
  register: (name: string, email: string, password: string) => Promise<void>
  logout: () => void
}

const storageKey = 'taskflow.session'

const SessionContext = createContext<SessionContextValue | null>(null)

function readStoredSession(): Session {
  const raw = localStorage.getItem(storageKey)
  if (!raw) {
    return { token: null, user: null }
  }

  try {
    return JSON.parse(raw) as Session
  } catch {
    return { token: null, user: null }
  }
}

export function SessionProvider({ children }: PropsWithChildren) {
  const [session, setSession] = useState<Session>(() => readStoredSession())
  const isReady = true

  useEffect(() => {
    if (session.token && session.user) {
      localStorage.setItem(storageKey, JSON.stringify(session))
      return
    }

    localStorage.removeItem(storageKey)
  }, [session])

  async function login(email: string, password: string) {
    const result = await api.login(email, password)
    setSession(result)
  }

  async function register(name: string, email: string, password: string) {
    const result = await api.register(name, email, password)
    setSession(result)
  }

  function logout() {
    setSession({ token: null, user: null })
  }

  return (
    <SessionContext.Provider value={{ ...session, isReady, login, register, logout }}>
      {children}
    </SessionContext.Provider>
  )
}

export function useSession() {
  const value = useContext(SessionContext)
  if (!value) {
    throw new Error('useSession must be used within SessionProvider')
  }

  return value
}
