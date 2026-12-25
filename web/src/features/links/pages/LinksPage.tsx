import { Card, Notice } from '../../../components/ui'
import { ResendVerification } from '../../../components/ResendVerification'
import { usePageTitle } from '../../../hooks/usePageTitle'
import { useSession } from '../../account'
import { CreatedNotice } from '../components/CreatedNotice'
import { CreateForm } from '../components/CreateForm'
import { LinkList } from '../components/LinkList'
import { useCreateForm } from '../hooks/useCreateForm'

export function LinksPage() {
  usePageTitle()
  const account = useSession().data?.account
  // The route requires a session.
  return account ? <Links email={account.email} verified={account.emailVerified} /> : null
}

function Links({ email, verified }: { email: string; verified: boolean }) {
  const state = useCreateForm(email)

  return (
    <div className="flex flex-col gap-4">
      <h1 className="mb-0">Create a link</h1>
      {verified ? (
        <>
          <CreateForm state={state} />
          {state.created && <CreatedNotice key={state.created.id} link={state.created} />}
          <LinkList owner={email} />
        </>
      ) : (
        <Card className="flex flex-col gap-4">
          <Notice>Verify your email to create links.</Notice>
          <ResendVerification email={email} />
        </Card>
      )}
    </div>
  )
}
