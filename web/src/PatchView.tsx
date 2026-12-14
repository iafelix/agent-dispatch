export type PatchLineKind = 'meta' | 'hunk' | 'add' | 'del' | 'equal'

// lineKind classifies one line of a unified diff. The file headers start with +++ and ---,
// so they are checked before the single-character markers.
export function lineKind(line: string): PatchLineKind {
  if (/^(diff --git|index |new file|deleted file|similarity|rename |old mode|new mode|\+\+\+ |--- )/.test(line)) return 'meta'
  if (line.startsWith('@@')) return 'hunk'
  if (line.startsWith('+')) return 'add'
  if (line.startsWith('-')) return 'del'
  return 'equal'
}

// The patch is agent-written code, so every line is rendered as text, never as HTML.
export function PatchView({ patch }: { patch: string }) {
  return (
    <pre className="diff" aria-label="Code changes">
      {patch.split('\n').map((line, i) => (
        <div key={i} className={`patch-${lineKind(line)}`}>
          {line}
        </div>
      ))}
    </pre>
  )
}
