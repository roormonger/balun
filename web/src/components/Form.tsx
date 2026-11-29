import { Card, Description, Label, ListBox, NumberField, Select, Switch } from '@heroui/react'
import type { ReactNode } from 'react'

// Small building blocks shared by the settings forms.

export function Section({ title, description, children }: { title: string; description?: string; children: ReactNode }) {
  return (
    <Card>
      <Card.Header>
        <Card.Title>{title}</Card.Title>
        {description && <Card.Description>{description}</Card.Description>}
      </Card.Header>
      <Card.Content className="flex flex-col gap-4">{children}</Card.Content>
    </Card>
  )
}

export function Toggle({ label, description, on, onChange }: { label: string; description?: string; on: boolean; onChange: (v: boolean) => void }) {
  return (
    <div className="flex flex-col gap-0.5">
      <Switch isSelected={on} onChange={onChange}>
        <Switch.Content>
          <Switch.Control>
            <Switch.Thumb />
          </Switch.Control>
          {label}
        </Switch.Content>
      </Switch>
      {description && <p className="ml-12 text-xs text-muted">{description}</p>}
    </div>
  )
}

export function Num({ label, hint, min, max, value, onChange, className = 'w-48' }: { className?: string; label: string; hint?: string; min: number; max: number; value: number; onChange: (v: number) => void }) {
  return (
    <NumberField className={className} minValue={min} maxValue={max} value={value} onChange={(v) => onChange(Number.isNaN(v) ? min : v)}>
      <Label>{label}</Label>
      <NumberField.Group>
        <NumberField.DecrementButton />
        <NumberField.Input />
        <NumberField.IncrementButton />
      </NumberField.Group>
      {hint && <Description>{hint}</Description>}
    </NumberField>
  )
}

export function Pick({ label, hint, value, options, onChange, className = 'max-w-md' }: { className?: string; label: string; hint?: string; value: string; options: { id: string; label: string }[]; onChange: (v: string) => void }) {
  return (
    <Select className={className} variant="secondary" value={value} onChange={(k) => onChange(String(k))}>
      <Label>{label}</Label>
      <Select.Trigger>
        <Select.Value />
        <Select.Indicator />
      </Select.Trigger>
      {hint && <Description>{hint}</Description>}
      <Select.Popover>
        <ListBox>
          {options.map((o) => (
            <ListBox.Item key={o.id} id={o.id} textValue={o.label}>
              {o.label}
              <ListBox.ItemIndicator />
            </ListBox.Item>
          ))}
        </ListBox>
      </Select.Popover>
    </Select>
  )
}

// A flat group of fields with a heading, for use inside a modal (where nested cards look heavy).
export function Group({ title, description, children }: { title: string; description?: string; children: ReactNode }) {
  return (
    <section className="flex flex-col gap-4 border-t border-separator pt-5 first:border-t-0 first:pt-0">
      <div>
        <h3 className="text-base font-semibold">{title}</h3>
        {description && <p className="text-sm text-muted">{description}</p>}
      </div>
      {children}
    </section>
  )
}
