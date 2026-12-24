import { Button, type ButtonProps } from './Button'
import { Icon, type IconName } from './Icon'
import { Tooltip } from './Tooltip'

export interface IconButtonProps extends Omit<ButtonProps, 'children' | 'iconOnly' | 'aria-label'> {
  icon: IconName
  // The accessible name, which says what the button is about.
  label: string
  // The short name, shown in the tooltip.
  tooltip: string
  tooltipAbove?: boolean
}

export function IconButton({ icon, label, tooltip, tooltipAbove, variant = 'secondary', ...props }: IconButtonProps) {
  return (
    <Tooltip text={tooltip} above={tooltipAbove}>
      <Button {...props} variant={variant} iconOnly aria-label={label}>
        <Icon name={icon} />
      </Button>
    </Tooltip>
  )
}
