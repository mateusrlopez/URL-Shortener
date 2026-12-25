import type { Feature } from '../../app/feature'
import { AccountPage } from './pages/AccountPage'
import { ForgotPasswordPage } from './pages/ForgotPasswordPage'
import { LoginPage } from './pages/LoginPage'
import { ResetPasswordPage } from './pages/ResetPasswordPage'
import { SignupPage } from './pages/SignupPage'
import { VerifyEmailPage } from './pages/VerifyEmailPage'

export { useSession, useSessionSync } from './hooks/useSession'
export { loginPath } from './utils/returnTo'
export { logOut } from './utils/session'

export const accountFeature: Feature = {
  routes: [
    { path: 'login', Component: LoginPage },
    { path: 'signup', Component: SignupPage },
    { path: 'forgot-password', Component: ForgotPasswordPage },
    { path: 'verify-email', Component: VerifyEmailPage },
    { path: 'reset-password', Component: ResetPasswordPage },
  ],
  protectedRoutes: [{ path: 'account', Component: AccountPage }],
  navigation: [],
}
