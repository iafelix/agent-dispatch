import { render, screen } from '@testing-library/react'
import { ReviewFindings } from './ReviewFindings'

const report = {
  summary: 'Checked requirements', findings: [], author_models: ['author'], reviewer_models: ['reviewer'],
  intake_version: 1, design_version: 2, code_version: 3,
}

it('keeps the human gate even when no findings were reported', () => {
  render(<ReviewFindings output={JSON.stringify(report)} />)
  expect(screen.getByText('No findings reported. Human approval is still required.')).toBeInTheDocument()
})

it('surfaces invalid JSON instead of crashing the stage', () => {
  render(<ReviewFindings output="{" />)
  expect(screen.getByRole('alert')).toHaveTextContent('not valid JSON')
})

it.each([
  null, {}, { ...report, summary: 1 }, { ...report, findings: {} },
  { ...report, author_models: {} }, { ...report, author_models: [1] },
  { ...report, reviewer_models: null }, { ...report, intake_version: '1' },
  { ...report, design_version: null }, { ...report, code_version: '3' },
  ...[null, {}, { severity: 'high' }, { severity: 'high', file: 'main.go' },
    { severity: 'high', file: 'main.go', line: 1 }].map((finding) => ({ ...report, findings: [finding] })),
])('surfaces malformed edited review output: %j', (value) => {
  render(<ReviewFindings output={JSON.stringify(value)} />)
  expect(screen.getByRole('alert')).toHaveTextContent('findings schema')
})
