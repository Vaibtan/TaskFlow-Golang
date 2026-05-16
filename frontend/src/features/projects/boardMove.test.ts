import { describe, expect, it } from 'vitest'

import type { Task } from '../../lib/types'

import { computeMovePayload } from './boardMove'

function task(id: string, status: Task['status']): Task {
  return {
    id,
    title: id,
    status,
    priority: 'medium',
    project_id: 'p1',
    assignee_id: null,
    created_by: 'u1',
    rank: id,
    due_date: null,
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
  }
}

const columns = [
  { status: 'todo' as const, tasks: [task('a', 'todo'), task('b', 'todo'), task('c', 'todo')] },
  { status: 'in_progress' as const, tasks: [task('x', 'in_progress')] },
  { status: 'done' as const, tasks: [] as Task[] },
]

describe('computeMovePayload', () => {
  it('reorders within the same column to the top', () => {
    expect(computeMovePayload(columns, 'c', 'todo', 0)).toEqual({
      status: 'todo',
      previous_task_id: null,
      next_task_id: 'a',
    })
  })

  it('reorders within the same column to the middle (excluding the moved task)', () => {
    // moving 'a' to index 1 among [b, c] -> between b and c
    expect(computeMovePayload(columns, 'a', 'todo', 1)).toEqual({
      status: 'todo',
      previous_task_id: 'b',
      next_task_id: 'c',
    })
  })

  it('moves to the bottom of another column', () => {
    expect(computeMovePayload(columns, 'a', 'in_progress', 1)).toEqual({
      status: 'in_progress',
      previous_task_id: 'x',
      next_task_id: null,
    })
  })

  it('moves into an empty column', () => {
    expect(computeMovePayload(columns, 'a', 'done', 0)).toEqual({
      status: 'done',
      previous_task_id: null,
      next_task_id: null,
    })
  })

  it('returns null for a no-op (same column, same position)', () => {
    expect(computeMovePayload(columns, 'b', 'todo', 1)).toBeNull()
  })
})
