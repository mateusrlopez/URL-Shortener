import { useQueryClient } from '@tanstack/react-query'
import { api } from '../../../api/client'
import { ResendVerification } from '../../../components/ResendVerification'
import { Button, Card, Icon, Notice, PasswordField } from '../../../components/ui'
import { usePageTitle } from '../../../hooks/usePageTitle'
import { useForm } from '../../../hooks/useForm'
import { useSession } from '../hooks/useSession'
import { confirmation, existingPassword, newPassword } from '../utils/fields'
import { endSession } from '../utils/session'

export function AccountPage() {
  usePageTitle('Account')
  const account = useSession().data?.account
  // The route requires a session.
  if (!account) {
    return null
  }

  return (
    <div className="flex flex-col gap-4">
      <h1 className="mb-0">Account</h1>
      <Card className="flex flex-col gap-4">
        <dl className="flex flex-col gap-3">
          <div>
            <dt className="text-sm text-muted">Email</dt>
            <dd>{account.email}</dd>
          </div>
          <div>
            <dt className="text-sm text-muted">Verification</dt>
            <dd className="flex items-center gap-2">
              <Icon name={account.emailVerified ? 'check' : 'warning'} />
              {account.emailVerified ? 'Verified' : 'Not verified'}
            </dd>
          </div>
        </dl>
        {!account.emailVerified && <ResendVerification email={account.email} />}
      </Card>
      <ChangePassword email={account.email} />
    </div>
  )
}

function ChangePassword({ email }: { email: string }) {
  const client = useQueryClient()
  const form = useForm(
    {
      currentPassword: existingPassword('Enter your current password.'),
      newPassword,
      confirmPassword: confirmation('newPassword'),
    },
    async (values) => {
      await api.PUT('/account/password', { body: values })
      // Every session ended, this one included: the route leads to the login.
      await endSession(client, 'password-changed')
    },
  )

  return (
    <Card className="flex flex-col gap-4">
      <h2>Change password</h2>
      <p className="text-muted">Every session ends, this one included, and you log in again.</p>
      {form.failure && <Notice variant="error">{form.failure}</Notice>}
      <form {...form.props} className="flex flex-col gap-4">
        {/* Tells a password manager whose password this is. */}
        <input type="text" name="username" autoComplete="username" value={email} readOnly hidden />
        <PasswordField
          label="Current password"
          name="currentPassword"
          autoComplete="current-password"
          error={form.errors.currentPassword}
        />
        <PasswordField
          label="New password"
          name="newPassword"
          autoComplete="new-password"
          hint="12 to 128 characters."
          error={form.errors.newPassword}
        />
        <PasswordField
          label="Confirm new password"
          name="confirmPassword"
          autoComplete="new-password"
          error={form.errors.confirmPassword}
        />
        <Button type="submit" className="sm:self-start" pending={form.pending}>
          Change password
        </Button>
      </form>
    </Card>
  )
}
