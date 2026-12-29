type PolicyHit = { id: string; title: string }

// The hit's type describes the policy, while a cross-reference needs the entity kind.
export function policyReferences(
  response: { results: PolicyHit[] },
  entityType: string,
  entityId: string,
) {
  return response.results
    .filter(hit => entityType !== 'policy' || hit.id !== entityId)
    .map(({ id, title }) => ({ id, title, type: 'policy' as const }))
}
