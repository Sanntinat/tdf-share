export function Wordmark() {
  return (
    <span className="wordmark">
      <svg viewBox="0 0 32 32" width="26" height="26" aria-hidden="true">
        <rect width="32" height="32" rx="7" fill="var(--ink)" />
        <path
          d="M10 8h9l5 5v11a1 1 0 0 1-1 1H10a1 1 0 0 1-1-1V9a1 1 0 0 1 1-1Z"
          fill="none"
          stroke="var(--paper)"
          strokeWidth="2"
          strokeLinejoin="round"
        />
        <path
          d="M13 18.5v-1.5a3 3 0 0 1 6 0v1.5M12.5 18.5h7v4h-7z"
          fill="none"
          stroke="var(--seal)"
          strokeWidth="1.8"
          strokeLinejoin="round"
        />
      </svg>
      tdf-share
    </span>
  )
}
