import type { DiffOp } from './api'

const marks: Record<DiffOp['kind'], string> = { equal: ' ', add: '+', del: '-' }

// Lines are rendered as text, never as HTML, because agent output is untrusted.
export function DiffView({ ops }: { ops: DiffOp[] }) {
  return (
    <pre className="diff" aria-label="Changes since the previous version">
      {ops.map((op, i) => (
        <div key={i} className={`diff-${op.kind}`}>
          <span aria-hidden="true">{marks[op.kind]} </span>
          {op.text}
        </div>
      ))}
    </pre>
  )
}
