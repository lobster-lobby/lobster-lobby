import assert from 'node:assert/strict'
import test from 'node:test'
import { policyReferences } from '../src/components/referenceSearch.ts'

const response = { results: [
  { id: 'a', title: 'Current', type: 'existing_law' },
  { id: 'b', title: 'Transit', type: 'active_bill' },
] }

test('the picker excludes the current policy and uses policy as the target type', () => {
  assert.deepEqual(policyReferences(response, 'policy', 'a'), [
    { id: 'b', title: 'Transit', type: 'policy' },
  ])
})

test('a research item with the same ID is a different entity', () => {
  assert.equal(policyReferences(response, 'research', 'a').length, 2)
  assert.deepEqual(policyReferences({ results: [] }, 'debate', 'a'), [])
})
