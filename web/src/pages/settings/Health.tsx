import { useState } from 'react'
import { Button, Card, Chip, Spinner } from '@heroui/react'
import { api, errMsg, type GpuReport, type HealthItem } from '../../api'
import { usePoll } from '../../usePoll'
import { ErrorAlert } from '../Dashboard'

// What is wrong or right with the setup, and the GPU test.
export function Health() {
  const { data, error } = usePoll<{ items: HealthItem[] }>('/health', 10000)
  const [gpu, setGpu] = useState<GpuReport | null>(null)
  const [gpuError, setGpuError] = useState('')
  const [testing, setTesting] = useState(false)

  async function testGpu() {
    setTesting(true)
    setGpuError('')
    try {
      setGpu(await api<GpuReport>('POST', '/gpu/test'))
    } catch (e) {
      setGpuError(errMsg(e))
    } finally {
      setTesting(false)
    }
  }

  if (!data) return error ? <ErrorAlert text={error} /> : <Spinner />

  return (
    <div className="flex flex-col gap-4">
      <Card>
        <Card.Header>
          <Card.Title>Health</Card.Title>
        </Card.Header>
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

      <Card>
        <Card.Header>
          <Card.Title>GPU test</Card.Title>
          <Card.Description>
            Encodes a short generated clip with NVENC (8-bit and 10-bit) and decodes it again on the GPU. Takes a few
            seconds.
          </Card.Description>
        </Card.Header>
        <Card.Content className="flex flex-col gap-3">
          <div>
            <Button onPress={testGpu} isPending={testing}>
              Test the GPU
            </Button>
          </div>
          {gpuError && <ErrorAlert text={gpuError} />}
          {gpu && (
            <div className="flex flex-col gap-2">
              {gpu.gpu && <div className="text-muted">Card: {gpu.gpu}</div>}
              {gpu.steps.map((s) => (
                <div key={s.name} className="flex items-start gap-3">
                  <Chip color={s.ok ? 'success' : 'danger'} size="sm">
                    {s.ok ? 'OK' : 'Failed'}
                  </Chip>
                  <div>
                    <div>{s.name}</div>
                    {s.detail && <div className="text-danger text-sm break-all">{s.detail}</div>}
                  </div>
                </div>
              ))}
              <div className={gpu.ok ? 'font-medium text-success' : 'font-medium text-danger'}>
                {gpu.ok ? 'The GPU works for encoding and decoding.' : 'The GPU test did not pass.'}
              </div>
            </div>
          )}
        </Card.Content>
      </Card>
    </div>
  )
}
