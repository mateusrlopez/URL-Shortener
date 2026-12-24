import { createElement } from 'react'
import type { Feature } from '../../app/feature'
import { RequireSession } from '../../app/RequireSession'
import { AccountPage } from './AccountPage'
import { ForgotPasswordPage } from './ForgotPasswordPage'
import { LoginPage } from './LoginPage'
import { ResetPasswordPage } from './ResetPasswordPage'
import { SignupPage } from './SignupPage'
import { VerifyEmailPage } from './VerifyEmailPage'

export const accountFeature: Feature = {
  routes: [
    { path: 'login', Component: LoginPage },
    { path: 'signup', Component: SignupPage },
    { path: 'forgot-password', Component: ForgotPasswordPage },
    { path: 'verify-email', Component: VerifyEmailPage },
    { path: 'reset-password', Component: ResetPasswordPage },
    { element: createElement(RequireSession), children: [{ path: 'account', Component: AccountPage }] },
  ],
  navigation: [],
}
