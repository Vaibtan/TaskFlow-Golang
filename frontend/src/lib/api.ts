import type { Project, ProjectDetail, ProjectInsights, ProjectStats, Task, User } from './types'

export class ApiError extends Error {
  status: number
  fields?: Record<string, string>

  constructor(message: string, status: number, fields?: Record<string, string>) {
    super(message)
    this.status = status
    this.fields = fields
  }
}

type RequestOptions = {
  method?: string
  token?: string | null
  body?: unknown
}

async function request<T>(path: string, options: RequestOptions = {}): Promise<T> {
  const response = await fetch(`/api${path}`, {
    method: options.method ?? 'GET',
    headers: {
      'Content-Type': 'application/json',
      ...(options.token ? { Authorization: `Bearer ${options.token}` } : {}),
    },
    body: options.body ? JSON.stringify(options.body) : undefined,
  })

  if (response.status === 204) {
    return undefined as T
  }

  const data = await response.json()

  if (!response.ok) {
    throw new ApiError(data.error ?? 'request failed', response.status, data.fields)
  }

  return data as T
}

export const api = {
  login(email: string, password: string) {
    return request<{ token: string; user: User }>('/auth/login', {
      method: 'POST',
      body: { email, password },
    })
  },
  register(name: string, email: string, password: string) {
    return request<{ token: string; user: User }>('/auth/register', {
      method: 'POST',
      body: { name, email, password },
    })
  },
  listProjects(token: string, page = 1) {
    return request<{ projects: Project[]; meta: { page: number; limit: number; total: number } }>(
      `/projects?page=${page}&limit=12`,
      { token },
    )
  },
  createProject(token: string, payload: { name: string; description: string }) {
    return request<Project>('/projects', { method: 'POST', token, body: payload })
  },
  getProject(token: string, projectId: string) {
    return request<ProjectDetail>(`/projects/${projectId}`, { token })
  },
  updateProject(token: string, projectId: string, payload: { name: string; description: string }) {
    return request<Project>(`/projects/${projectId}`, { method: 'PATCH', token, body: payload })
  },
  deleteProject(token: string, projectId: string) {
    return request<void>(`/projects/${projectId}`, { method: 'DELETE', token })
  },
  listTasks(
    token: string,
    projectId: string,
    filters: { status?: string; assignee?: string; page?: number },
  ) {
    const params = new URLSearchParams()
    params.set('page', String(filters.page ?? 1))
    params.set('limit', '30')
    if (filters.status) params.set('status', filters.status)
    if (filters.assignee) params.set('assignee', filters.assignee)

    return request<{ tasks: Task[]; meta: { page: number; limit: number; total: number } }>(
      `/projects/${projectId}/tasks?${params.toString()}`,
      { token },
    )
  },
  createTask(
    token: string,
    projectId: string,
    payload: {
      title: string
      description: string
      priority: string
      assignee_id?: string
      due_date?: string
      status?: string
    },
  ) {
    return request<Task>(`/projects/${projectId}/tasks`, { method: 'POST', token, body: payload })
  },
  updateTask(token: string, taskId: string, payload: Record<string, unknown>) {
    return request<Task>(`/tasks/${taskId}`, { method: 'PATCH', token, body: payload })
  },
  moveTask(
    token: string,
    taskId: string,
    payload: { status: string; previous_task_id: string | null; next_task_id: string | null },
  ) {
    return request<Task>(`/tasks/${taskId}/move`, { method: 'POST', token, body: payload })
  },
  deleteTask(token: string, taskId: string) {
    return request<void>(`/tasks/${taskId}`, { method: 'DELETE', token })
  },
  getDescription(token: string, taskId: string) {
    return request<{ text: string; version: number; updated_at: string }>(
      `/tasks/${taskId}/description`,
      { token },
    )
  },
  saveDescription(token: string, taskId: string, text: string) {
    return request<{ text: string; version: number; updated_at: string }>(
      `/tasks/${taskId}/description`,
      { method: 'PUT', token, body: { text } },
    )
  },
  getProjectStats(token: string, projectId: string) {
    return request<ProjectStats>(`/projects/${projectId}/stats`, { token })
  },
  getProjectInsights(token: string, projectId: string, window = '30d') {
    return request<ProjectInsights>(`/projects/${projectId}/insights?window=${encodeURIComponent(window)}`, {
      token,
    })
  },
  searchUsers(token: string, query: string) {
    return request<{ users: User[] }>(`/users?query=${encodeURIComponent(query)}`, { token })
  },
}
