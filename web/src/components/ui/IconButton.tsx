import { Button, type ButtonProps } from './Button'
import { Icon, type IconName } from './Icon'
import { Tooltip, type TooltipProps } from './Tooltip'

export interface IconButtonProps extends Omit<ButtonProps, 'children' | 'iconOnly' | 'variant' | 'aria-label'> {
  icon: IconName
  // The accessible name, which says what the button is about.
  label: string
  // The short name, shown in the tooltip. The label, unless it is too long.
  tooltip?: string
  tooltipPlacement?: TooltipProps['placement']
}

export function IconButton({ icon, label, tooltip = label, tooltipPlacement, ...props }: IconButtonProps) {
  return (
    <Tooltip text={tooltip} placement={tooltipPlacement}>
      <Button {...props} variant="plain" iconOnly aria-label={label}>
        <Icon name={icon} />
      </Button>
    </Tooltip>
  )
}
