export type User = {
  id: string
  name: string
  email: string
  created_at?: string
}

export type Project = {
  id: string
  name: string
  description?: string
  owner_id: string
  created_at: string
}

export type Task = {
  id: string
  title: string
  description?: string
  status: 'todo' | 'in_progress' | 'done'
  priority: 'low' | 'medium' | 'high'
  project_id: string
  assignee_id: string | null
  created_by: string
  due_date: string | null
  created_at: string
  updated_at: string
}

export type Paginated<T> = {
  meta: {
    page: number
    limit: number
    total: number
  }
} & T

export type ProjectDetail = Project & {
  tasks: Task[]
}

export type ProjectStats = {
  by_status: Record<string, number>
  by_assignee: Array<{
    assignee_id: string | null
    name: string
    count: number
  }>
}
