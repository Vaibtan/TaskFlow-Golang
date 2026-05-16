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
  rank: string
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

export type ProjectInsights = {
  summary: {
    total_tasks: number
    overdue_tasks: number
    completed_in_window: number
    average_cycle_time_days: number
  }
  by_status: Record<string, number>
  by_priority: Record<string, number>
  workload_by_assignee: Array<{
    assignee_id: string | null
    name: string
    total: number
    overdue: number
  }>
  throughput: Array<{
    date: string
    completed: number
  }>
  recent_activity: Array<{
    id: string
    task_id: string | null
    event_type: string
    task_title: string
    actor_id: string | null
    actor_name: string
    from_status: string | null
    to_status: string | null
    occurred_at: string
  }>
}
