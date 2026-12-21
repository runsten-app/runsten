export function validate(name: string, place: string, source: string) {
  const issues = {
    name: !name.trim() || Array.from(name.trim()).length > 80,
    place: !place,
    source: !/^[A-Za-z0-9_-]{1,64}$/.test(source),
  }
  const body = Object.values(issues).some(Boolean)
    ? undefined
    : { action: 'create' as const, name: name.trim(), place, source }
  return { issues, body }
}
