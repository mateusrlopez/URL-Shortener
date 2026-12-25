// The control that was used is gone with what it asked for: the focus goes to
// the content that replaced it, unless the person moved on in the meantime.
export function focusContent(opener: Element | null) {
  if (document.activeElement === opener || document.activeElement === document.body) {
    document.getElementById('content')?.focus()
  }
}
