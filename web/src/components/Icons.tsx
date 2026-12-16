const base = {
  width: 15,
  height: 15,
  viewBox: "0 0 16 16",
  fill: "none",
  stroke: "currentColor",
  strokeWidth: 1.5,
  strokeLinecap: "round" as const,
  strokeLinejoin: "round" as const,
};

export const LayersIcon = () => (
  <svg {...base}>
    <path d="M8 2.2 13.5 5.2 8 8.2 2.5 5.2 8 2.2Z" />
    <path d="m2.5 8.1 5.5 3 5.5-3" />
    <path d="m2.5 10.9 5.5 3 5.5-3" />
  </svg>
);

export const PulseIcon = () => (
  <svg {...base}>
    <circle cx="8" cy="8" r="5.8" />
    <path d="M8 2.2A5.8 5.8 0 0 1 13.8 8H8V2.2Z" fill="currentColor" stroke="none" />
  </svg>
);

export const AlertIcon = () => (
  <svg {...base}>
    <path d="M8 2.4 13.8 13H2.2L8 2.4Z" />
    <path d="M8 6.3v3" />
    <circle cx="8" cy="11.2" r="0.6" fill="currentColor" stroke="none" />
  </svg>
);

export const FolderIcon = () => (
  <svg {...base}>
    <path d="M2.2 4.4c0-.7.5-1.2 1.2-1.2h3l1.3 1.4h4.9c.7 0 1.2.5 1.2 1.2v6.2c0 .7-.5 1.2-1.2 1.2H3.4c-.7 0-1.2-.5-1.2-1.2V4.4Z" />
  </svg>
);

export const RepoIcon = () => (
  <svg {...base} width={13} height={13}>
    <circle cx="5" cy="4" r="1.5" />
    <circle cx="5" cy="12" r="1.5" />
    <circle cx="11.5" cy="7.5" r="1.5" />
    <path d="M5 5.5v5" />
    <path d="M5 6.5c0 1.2 1 1.5 2.5 1.5H10" />
  </svg>
);

export const PlusIcon = () => (
  <svg {...base}>
    <path d="M8 3.2v9.6M3.2 8h9.6" />
  </svg>
);

export const SunIcon = () => (
  <svg {...base}>
    <circle cx="8" cy="8" r="2.7" />
    <path d="M8 2v1.3M8 12.7V14M2 8h1.3M12.7 8H14M3.8 3.8l.9.9M11.3 11.3l.9.9M12.2 3.8l-.9.9M4.7 11.3l-.9.9" />
  </svg>
);

export const MoonIcon = () => (
  <svg {...base}>
    <path d="M12.8 9.6A5.2 5.2 0 1 1 6.4 3.2a4.2 4.2 0 0 0 6.4 6.4Z" />
  </svg>
);

export const PauseIcon = () => (
  <svg {...base}>
    <path d="M5.8 3.5v9M10.2 3.5v9" />
  </svg>
);

export const PlayIcon = () => (
  <svg {...base}>
    <path d="M5 3.4 12.5 8 5 12.6V3.4Z" fill="currentColor" stroke="none" />
  </svg>
);

export const RefreshIcon = () => (
  <svg {...base}>
    <path d="M13 8a5 5 0 1 1-1.3-3.4" />
    <path d="M13 2.8v2.6h-2.6" />
  </svg>
);

export const LockIcon = () => (
  <svg {...base}>
    <rect x="3.2" y="7.2" width="9.6" height="6.4" rx="1.6" />
    <path d="M5.5 7.2V5.3a2.5 2.5 0 0 1 5 0v1.9" />
  </svg>
);

export const SlidersIcon = () => (
  <svg {...base} width={13} height={13}>
    <path d="M2.5 4.5h11M2.5 8h11M2.5 11.5h11" />
    <circle cx="5.5" cy="4.5" r="1.2" fill="var(--sidebar)" />
    <circle cx="10.5" cy="8" r="1.2" fill="var(--sidebar)" />
    <circle cx="6.5" cy="11.5" r="1.2" fill="var(--sidebar)" />
  </svg>
);

export const DeviceIcon = () => (
  <svg {...base} width={14} height={14}>
    <rect x="2.5" y="3" width="11" height="7.5" rx="1.2" />
    <path d="M1.5 12.5h13" />
  </svg>
);
