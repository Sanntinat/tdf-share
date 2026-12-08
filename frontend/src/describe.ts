import type { Policy } from './api'

// describePolicy says in plain words who can open a file.
export function describePolicy(policy: Policy): string {
  const who =
    policy.level === 'public' || policy.level === 'internal'
      ? 'Everyone in the organization'
      : `People cleared for ${policy.level} data`
  if (policy.departments.length === 0) return `${who} can open it.`
  return `${who} in ${listJoin(policy.departments.map(departmentLabel))} can open it.`
}

function listJoin(items: string[]): string {
  if (items.length <= 1) return items.join('')
  return `${items.slice(0, -1).join(', ')} or ${items[items.length - 1]}`
}

// departmentLabel turns a department value into a label: short ones are
// acronyms (hr, it), longer ones get a capital letter.
export function departmentLabel(d: string): string {
  return d.length <= 3 ? d.toUpperCase() : d.charAt(0).toUpperCase() + d.slice(1)
}
