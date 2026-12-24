// Joins class names, leaving out the ones that do not apply.
export function cx(...classes: (string | false | undefined)[]): string {
  return classes.filter(Boolean).join(' ')
}
