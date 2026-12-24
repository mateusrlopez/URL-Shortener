const param = 'returnTo'

// The login that comes back to this page.
export function loginPath({ pathname, search }: { pathname: string; search: string }): string {
  return `/login?${new URLSearchParams({ [param]: pathname + search })}`
}

// Where the login goes afterwards. The address comes from whoever wrote the
// link, so only a path of this application is accepted: never another site.
export function returnPath(search: string): string {
  const value = new URLSearchParams(search).get(param)
  if (!value?.startsWith('/')) {
    return '/'
  }
  // Read as the browser would: "//host", and also "/\host" or a tab between the
  // two, are the address of another site, which the origin gives away.
  const url = new URL(value, window.location.origin)
  const path = url.pathname + url.search + url.hash
  // "/.//host" is a path here that becomes "//host", another site.
  return url.origin === window.location.origin && !path.startsWith('//') ? path : '/'
}
