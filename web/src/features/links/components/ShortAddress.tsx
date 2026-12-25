import { Fragment } from 'react'
import { shownAddress } from '../utils/address'

// Wraps after each "/" before it breaks a name, and is never cut.
export function ShortAddress({ url }: { url: string }) {
  return shownAddress(url)
    .split('/')
    .map((part, i) => (
      <Fragment key={i}>
        {i > 0 && (
          <>
            /<wbr />
          </>
        )}
        {part}
      </Fragment>
    ))
}
