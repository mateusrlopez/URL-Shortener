// The seeded links, by the rule in the package comment of server/cmd/seed. It
// runs in k6 and in Node, so it imports nothing.

export const linkCount = 100000;

const alphabet = '0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz';
const keyLength = 7;
const keySpace = 62 ** keyLength;
const multiplier = 69000000001;

// key returns the key of link i. Every product is below 2^53, so it is exact.
export function key(i) {
  let n = ((i + 1) * multiplier) % keySpace;
  let out = '';
  for (let position = 0; position < keyLength; position++) {
    out = alphabet[n % 62] + out;
    n = Math.floor(n / 62);
  }
  return out;
}

export function destination(i) {
  return `https://example.com/seed/${i}`;
}
