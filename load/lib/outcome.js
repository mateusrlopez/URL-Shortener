// What a k6 response counts as. It runs in k6 and in Node.

const statuses = [200, 404, 410, 500, 502, 503, 504];

// The kinds of failure, each one a counter of the k6 script.
export const failureKinds = [
  ...statuses.map((status) => `status_${status}`),
  'status_other',
  'wrong_destination',
  'timeout',
  'connection_refused',
  'connection_reset',
  'network_other',
];

// Codes of k6: https://grafana.com/docs/k6/latest/javascript-api/error-codes/
const networkErrors = {
  1050: 'timeout',
  1211: 'timeout',
  1212: 'connection_refused',
  1220: 'connection_reset',
};

// failureKind returns '' for a 302 to the expected destination.
export function failureKind(status, errorCode, location, expected) {
  if (status === 0) return networkErrors[errorCode] || 'network_other';
  if (status === 302) return location === expected ? '' : 'wrong_destination';
  return statuses.includes(status) ? `status_${status}` : 'status_other';
}
