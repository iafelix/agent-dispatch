import type { ReviewFinding, ReviewReport } from './api'

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null
}

function isStrings(value: unknown): value is string[] {
  return Array.isArray(value) && value.every((item: unknown) => typeof item === 'string')
}

function isFinding(value: unknown): value is ReviewFinding {
  return isRecord(value) && typeof value.severity === 'string' && typeof value.file === 'string' &&
    typeof value.line === 'number' && typeof value.message === 'string'
}

function parseReport(output: string): ReviewReport | null {
  const value: unknown = JSON.parse(output)
  if (!isRecord(value) || typeof value.summary !== 'string' || !Array.isArray(value.findings) ||
    !value.findings.every(isFinding) || !isStrings(value.author_models) ||
    !isStrings(value.reviewer_models) || typeof value.intake_version !== 'number' ||
    typeof value.design_version !== 'number' || typeof value.code_version !== 'number') return null
  return { summary: value.summary, findings: value.findings, author_models: value.author_models,
    reviewer_models: value.reviewer_models, intake_version: value.intake_version,
    design_version: value.design_version, code_version: value.code_version }
}

export function ReviewFindings({ output }: { output: string }) {
  let review: ReviewReport | null
  try {
    review = parseReport(output)
  } catch {
    return <p role="alert" className="error">Review output is not valid JSON.</p>
  }
  if (review === null) return <p role="alert" className="error">Review output does not match the findings schema.</p>
  return (
    <section aria-labelledby="review-findings-title">
      <h3 id="review-findings-title">Review findings</h3>
      <p>{review.summary}</p>
      <p className="hint">Author: {review.author_models.join(', ')} · Reviewer: {review.reviewer_models.join(', ')} · Code v{review.code_version}</p>
      <p className="hint">Approved inputs: intake v{review.intake_version} · design v{review.design_version}</p>
      {review.findings.length === 0 ? <p>No findings reported. Human approval is still required.</p> : (
        <table>
          <thead><tr><th>Severity</th><th>Location</th><th>Finding</th></tr></thead>
          <tbody>{review.findings.map((finding, index) => (
            <tr key={index}><td>{finding.severity}</td><td>{finding.file}:{finding.line}</td><td>{finding.message}</td></tr>
          ))}</tbody>
        </table>
      )}
    </section>
  )
}
