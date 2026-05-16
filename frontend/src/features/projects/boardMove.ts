import type { Task } from '../../lib/types'

export type BoardColumn = {
  status: Task['status']
  tasks: Task[]
}

export type MovePayload = {
  status: Task['status']
  previous_task_id: string | null
  next_task_id: string | null
}

/**
 * Derives the server move payload from a drop. Columns are in display
 * (rank) order. `targetIndex` is the dragged task's desired final index
 * within the destination column once the move is applied. The dragged
 * task is excluded when picking neighbours so its own slot does not
 * shift the result. Returns null when the drop is a no-op (the task
 * already sits at that position in that column) so the caller can skip
 * the request.
 */
export function computeMovePayload(
  columns: BoardColumn[],
  activeId: string,
  targetStatus: Task['status'],
  targetIndex: number,
): MovePayload | null {
  const sourceColumn = columns.find((column) => column.tasks.some((task) => task.id === activeId))
  const destColumn = columns.find((column) => column.status === targetStatus)
  if (!destColumn) return null

  const rest = destColumn.tasks.filter((task) => task.id !== activeId)
  const clamped = Math.max(0, Math.min(targetIndex, rest.length))

  const previous = clamped > 0 ? rest[clamped - 1] : null
  const next = clamped < rest.length ? rest[clamped] : null

  if (sourceColumn && sourceColumn.status === targetStatus) {
    const currentIndex = sourceColumn.tasks.findIndex((task) => task.id === activeId)
    if (currentIndex === clamped) return null
  }

  return {
    status: targetStatus,
    previous_task_id: previous?.id ?? null,
    next_task_id: next?.id ?? null,
  }
}
