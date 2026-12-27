// What a client does: requests through NGINX, the flows of an account and the
// email that Mailpit received. Nothing here prints a password, a token or a
// cookie, and no error carries one.

import { randomUUID } from 'node:crypto';
import { request as send } from 'node:http';

export class Client {
  constructor(environment) {
    this.environment = environment;
    // Marks what this run created.
    this.run = randomUUID().slice(0, 8);
  }

  // request never fails: a request that got no answer has status 0.
  request(domain, path, { method = 'GET', headers = {}, body, timeout = 15_000 } = {}) {
    const { port } = this.environment;
    const sentAt = performance.now();
    return new Promise((resolve) => {
      let done = false;
      const finish = (status, received = {}, text = '') => {
        if (done) return;
        done = true;
        clearTimeout(timer);
        const answeredAt = performance.now();
        resolve({ status, headers: received, body: text, sentAt, answeredAt, ms: answeredAt - sentAt });
      };
      const sent = send(
        { host: '127.0.0.1', port, path, method, agent: false, headers: { Host: `${domain}:${port}`, ...headers, ...(body === undefined ? {} : { 'Content-Type': 'application/json', 'Content-Length': Buffer.byteLength(body) }) } },
        (response) => {
          let text = '';
          response.setEncoding('utf8');
          response.on('data', (chunk) => (text += chunk));
          response.on('end', () => finish(response.statusCode, response.headers, text));
          response.on('error', () => finish(0));
        },
      );
      const timer = setTimeout(() => {
        finish(0);
        sent.destroy();
      }, timeout);
      sent.on('error', () => finish(0));
      sent.end(body);
    });
  }

  redirect(path, options) {
    return this.request('s.localhost', path, options);
  }

  api(method, path, { body, cookie, timeout } = {}) {
    return this.request('app.localhost', `/api/v1${path}`, {
      method,
      timeout,
      headers: cookie ? { Cookie: cookie } : {},
      body: body === undefined ? undefined : JSON.stringify(body),
    });
  }

  // referrer marks the visits of one phase, to count their events in the
  // database.
  referrer(phase) {
    return `https://${phase}-${this.run}.example/`;
  }

  newAccount() {
    return { firstName: 'Fictitious', lastName: 'Person', email: `failures-${randomUUID()}@mail.example`, password: `failures-${randomUUID()}` };
  }

  signUp(account) {
    return this.api('POST', '/auth/signup', { body: account });
  }

  resend(account) {
    return this.api('POST', '/auth/resend-verification', { body: { email: account.email } });
  }

  async logIn({ email, password }) {
    const response = await this.api('POST', '/auth/login', { body: { email, password } });
    const cookies = (response.headers['set-cookie'] ?? []).map((c) => c.split(';')[0]);
    return { status: response.status, cookie: cookies.join('; ') };
  }

  createLink(cookie, body) {
    return this.api('POST', '/links', { cookie, body });
  }

  async mailpit(path) {
    try {
      const response = await fetch(`http://127.0.0.1:${this.environment.mailpitPort}/api/v1${path}`, { signal: AbortSignal.timeout(5000) });
      return response.ok ? await response.json() : null;
    } catch {
      return null;
    }
  }

  // verifications returns the tokens of the verification links sent to an
  // address, the newest first, once there are at least count of them.
  async verifications(address, count, limitMs = 15_000) {
    const found = await this.environment.waitFor(async () => {
      const search = await this.mailpit(`/search?query=${encodeURIComponent(`to:"${address}"`)}`);
      if (!search || search.messages.length < count) return null;
      const tokens = [];
      for (const { ID } of search.messages) {
        const message = await this.mailpit(`/message/${ID}`);
        const link = /http:\/\/\S+\/verify-email#token=(\S+)/.exec(message?.Text ?? '');
        if (link) tokens.push(link[1]);
      }
      return tokens.length >= count ? tokens : null;
    }, limitMs);
    return found?.value ?? null;
  }

  verify(token) {
    return this.api('POST', '/auth/verify-email', { body: { token } });
  }

  // many sends count requests, at most width at a time.
  // It ends only when every worker has, also after an error, so that none goes
  // on while the environment is restored.
  async many(count, width, one) {
    const answers = [];
    let next = 0;
    let failed = false;
    const worker = async () => {
      try {
        while (next < count && !failed) {
          this.environment.check();
          const i = next++;
          answers[i] = await one(i);
        }
      } catch (error) {
        failed = true;
        throw error;
      }
    };
    const ended = await Promise.allSettled(Array.from({ length: Math.min(width, count) }, worker));
    const error = ended.find((worker) => worker.status === 'rejected');
    if (error) throw error.reason;
    return answers;
  }

  // steady sends the requests of kinds one after the other in each of its
  // workers, with a pause, until stop.
  steady(kinds, { workers: more = {}, workersEach = 2, pauseMs = 30 } = {}) {
    const answers = [];
    let running = true;
    const workers = Object.entries(kinds).flatMap(([kind, one]) =>
      Array.from({ length: more[kind] ?? workersEach }, async () => {
        while (running && !this.environment.interrupted) {
          answers.push({ kind, ...(await one()) });
          await new Promise((resolve) => setTimeout(resolve, pauseMs));
        }
      }),
    );
    return {
      answers,
      stop: async () => {
        running = false;
        await Promise.all(workers);
        return answers;
      },
    };
  }
}

export const statuses = (answers) => {
  const counts = {};
  for (const { status } of answers) counts[status || 'no answer'] = (counts[status || 'no answer'] ?? 0) + 1;
  return Object.entries(counts).map(([status, n]) => `${n}× ${status}`).join(', ');
};
