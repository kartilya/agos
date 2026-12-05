/**
 * The Agos mark, "night water": the same drawing as the app icon
 * (public/favicon.svg). The .logo box rounds and clips it.
 */
export function Mark() {
  return (
    <svg viewBox="0 0 256 256" width="100%" height="100%" aria-hidden="true" focusable="false">
      <rect width="256" height="256" fill="#17191d" />
      <path d="M-4 158c44-38 88-38 132 0s88 38 132 0V260H-4Z" fill="#244cff" />
      <path d="M48 100c26.7-23 53.3-23 80 0s53.3 23 80 0" fill="none" stroke="#fff" strokeWidth="20" strokeLinecap="round" />
    </svg>
  )
}
