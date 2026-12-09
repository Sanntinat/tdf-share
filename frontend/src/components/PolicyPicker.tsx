import { Check } from 'lucide-react'
import { attributeFqn, type Level, levelRank, type Policy, type PolicyScheme } from '../api'
import { departmentLabel, describePolicy } from '../describe'

interface Props {
  scheme: PolicyScheme
  value: Policy
  // The classifier's level: the policy can go above it, never below.
  minLevel: Level
  onChange: (p: Policy) => void
  disabled?: boolean
  idPrefix: string
}

export function PolicyPicker({ scheme, value, minLevel, onChange, disabled, idPrefix }: Props) {
  const toggle = (d: string) => {
    const departments = value.departments.includes(d)
      ? value.departments.filter((x) => x !== d)
      : [...value.departments, d].sort()
    onChange({ ...value, departments })
  }

  return (
    <div className="policy">
      <fieldset className="policy-group" disabled={disabled}>
        <legend>Classification</legend>
        <div className="choice-row">
          {scheme.levels.map((l) => {
            const below = levelRank(l) < levelRank(minLevel)
            return (
              <label key={l} className={`choice choice-level level-${l}`} data-checked={value.level === l}>
                <input
                  type="radio"
                  name={`${idPrefix}-level`}
                  value={l}
                  checked={value.level === l}
                  disabled={below}
                  onChange={() => onChange({ ...value, level: l })}
                />
                {l}
              </label>
            )
          })}
        </div>
        <p className="policy-hint">
          The classifier rated it {minLevel}. You can raise the level, not lower it.
        </p>
      </fieldset>

      <fieldset className="policy-group" disabled={disabled}>
        <legend>Departments</legend>
        <div className="choice-row">
          {scheme.departments.map((d) => {
            const on = value.departments.includes(d)
            return (
              <label key={d} className="choice" data-checked={on}>
                <input type="checkbox" checked={on} onChange={() => toggle(d)} />
                {on && <Check size={14} aria-hidden="true" />}
                {departmentLabel(d)}
              </label>
            )
          })}
        </div>
        <p className="policy-hint">Pick none to share with every department.</p>
      </fieldset>

      <div className="policy-summary" aria-live="polite">
        <p>{describePolicy(value)}</p>
        <ul className="fqn-list" aria-label="OpenTDF attributes on the file">
          <li>
            <code className="fqn">{attributeFqn(scheme.namespace, 'classification', value.level)}</code>
          </li>
          {value.departments.map((d) => (
            <li key={d}>
              <code className="fqn">{attributeFqn(scheme.namespace, 'department', d)}</code>
            </li>
          ))}
        </ul>
      </div>
    </div>
  )
}
