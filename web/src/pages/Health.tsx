import { Card, Chip, Spinner } from '@heroui/react'
import type { HealthItem } from '../api'
import { usePoll } from '../usePoll'
import { ErrorAlert } from './Jobs'

export default function Health() {
  const { data, error } = usePoll<{ items: HealthItem[] }>('/health', 10000)
  if (!data) return error ? <ErrorAlert text={error} /> : <Spinner />

  return (
    <div className="flex flex-col gap-4">
      <h1 className="text-xl font-semibold">Health</h1>
      <Card>
        <Card.Content className="flex flex-col divide-y divide-separator">
          {data.items.map((i) => (
            <div key={i.name} className="flex items-start gap-4 py-3 first:pt-0 last:pb-0">
              <Chip color={i.ok ? 'success' : 'danger'} size="sm">
                {i.ok ? 'OK' : 'Problem'}
              </Chip>
              <div className="w-48 shrink-0 font-medium">{i.name}</div>
              <div className={i.ok ? 'text-muted' : 'text-danger'}>{i.detail}</div>
            </div>
          ))}
        </Card.Content>
      </Card>
    </div>
  )
}
