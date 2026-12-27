// Mailpit stopped: nothing but the delivery of email is lost.

import { events, normal, redirects } from './common.js';

export default async function mailpit(context) {
  const { environment, client } = context;
  await environment.forgetLimits();
  await environment.stop('mailpit');
  const down = (await client.mailpit('/messages')) === null;
  await redirects(context, 'mail.redirect');
  await events(context, 'mail.metrics', 'mail');

  const account = client.newAccount();
  const signed = await client.signUp(account);
  const rows = Number(await environment.sql(`SELECT count(*) FROM users WHERE email = '${account.email}'`));
  const session = await client.logIn(account);
  context.report(
    'mail.management.created',
    down && signed.status === 202 && rows === 1 && session.status === 204 && signed.ms < 5000,
    `Mailpit ${down ? 'down' : 'STILL ANSWERS'}, sign-up ${signed.status} after ${signed.ms.toFixed(0)} ms, ${rows} account, login ${session.status}`,
  );
  const whileDown = await client.resend(account);

  await environment.start('mailpit');
  // Mailpit keeps nothing across a restart, and an email that failed is not
  // tried again: what arrives now is what was asked for now, or what was still
  // waiting to be sent.
  const resent = await client.resend(account);
  let tokens = resent.status === 202 ? await client.verifications(account.email, 1) : null;
  let verified = tokens ? await client.verify(tokens[0]) : { status: 0 };
  // An email that was still waiting to be sent may arrive first, and the resend
  // cancels its link.
  if (verified.status === 422) {
    tokens = await client.verifications(account.email, 2);
    if (tokens) verified = await client.verify(tokens[0]);
  }
  context.report(
    'mail.management.resent',
    whileDown.status === 202 && resent.status === 202 && verified.status === 204,
    `resend ${whileDown.status} while down and ${resent.status} after, email ${tokens ? 'arrived' : 'did not arrive'}, verification ${verified.status}`,
  );
  await normal(context, 'mail.between', 'mail-normal');
}
