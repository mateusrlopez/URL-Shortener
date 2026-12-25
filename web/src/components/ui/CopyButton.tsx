import { useEffect, useRef, useState } from 'react'
import { Button, type ButtonProps } from './Button'
import { cx } from '../../utils/cx'

export interface CopyButtonProps extends Omit<ButtonProps, 'onClick' | 'pending' | 'children'> {
  // What goes to the clipboard.
  value: string
  label?: string
}

// How long the button says that it copied.
const confirmationTime = 2000

// The address it copies is on the screen, where it can be selected by hand.
export function CopyButton({ value, label = 'Copy', variant = 'secondary', className, ...props }: CopyButtonProps) {
  const [result, setResult] = useState<'copied' | 'failed'>()
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined)

  useEffect(() => () => clearTimeout(timer.current), [])

  async function copy() {
    clearTimeout(timer.current)
    setResult(undefined)
    try {
      // Throws as well where there is no clipboard at all.
      await navigator.clipboard.writeText(value)
      setResult('copied')
      timer.current = setTimeout(() => setResult(undefined), confirmationTime)
    } catch {
      setResult('failed')
    }
  }

  const shown = result ?? 'idle'
  const texts = { idle: label, copied: 'Copied', failed: 'Not copied' }

  return (
    <div className={cx('flex min-w-0 flex-col items-start gap-1', className)}>
      <Button {...props} variant={variant} onClick={copy}>
        {/* All in one cell, so that the button keeps the width of the widest. */}
        <span className="grid">
          {Object.entries(texts).map(([key, text]) => (
            <span
              key={key}
              aria-hidden={key !== shown || undefined}
              className={cx('col-start-1 row-start-1', key !== shown && 'invisible')}
            >
              {text}
            </span>
          ))}
        </span>
      </Button>
      {/* Always on the page, so that what arrives in it is announced. */}
      <p role="status" className={result === 'failed' ? 'text-sm text-danger' : 'sr-only'}>
        {result === 'copied' && 'Copied to the clipboard.'}
        {result === 'failed' && 'Copying failed. Select the address and copy it by hand.'}
      </p>
    </div>
  )
}
