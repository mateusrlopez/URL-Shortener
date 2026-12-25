// A short address is shown without its scheme, and copied in full.
export const shownAddress = (shortUrl: string) => shortUrl.replace(/^https?:\/\//i, '')
