import { Button, type ButtonProps } from './Button'
import { Icon, type IconName } from './Icon'

export interface IconButtonProps extends Omit<ButtonProps, 'children' | 'iconOnly' | 'variant' | 'aria-label'> {
  icon: IconName
  // The accessible name, which says what the button is about.
  label: string
}

export function IconButton({ icon, label, ...props }: IconButtonProps) {
  return (
    <Button {...props} variant="plain" iconOnly aria-label={label}>
      <Icon name={icon} />
    </Button>
  )
}
