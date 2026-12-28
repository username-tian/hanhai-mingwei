/** The names the provider APIs accept. The server holds the same rule. */
const instanceNamePattern = /^[0-9A-Za-z_.\p{Script=Han}-]+$/u;

/** Says whether an instance name is one the provider APIs accept. */
export function isValidInstanceName(name: string) {
  return (
    instanceNamePattern.test(name) &&
    !name.startsWith('.') &&
    !name.endsWith('.') &&
    !name.includes('..') &&
    [...name].length <= 128
  );
}
