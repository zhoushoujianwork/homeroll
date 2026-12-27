import { useId } from "react";
import type { SourceIconKind } from "./provenance";

const SQUIRCLE_128 =
  "M 64 6 C 118 6 122 10 122 64 C 122 118 118 122 64 122 C 10 122 6 118 6 64 C 6 10 10 6 64 6 Z";
const SQUIRCLE_128_INNER =
  "M 64 7.5 C 116.5 7.5 120.5 11.5 120.5 64 C 120.5 116.5 116.5 120.5 64 120.5 C 11.5 120.5 7.5 116.5 7.5 64 C 7.5 11.5 11.5 7.5 64 7.5 Z";

export function BrandLogo({
  size = 28,
  className,
}: {
  size?: number;
  className?: string;
}) {
  const uid = useId().replace(/:/g, "");
  const clipId = `hr-m2-sq-${uid}`;
  const bgId = `hr-m2-bg-${uid}`;
  const bloomId = `hr-m2-bloom-${uid}`;
  const glassId = `hr-m2-glass-${uid}`;
  const rimId = `hr-m2-rim-${uid}`;

  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 128 128"
      fill="none"
      className={className}
      aria-hidden="true"
    >
      <defs>
        <clipPath id={clipId}>
          <path d={SQUIRCLE_128} />
        </clipPath>
        <linearGradient id={bgId} x1="0.1" y1="0" x2="0.9" y2="1">
          <stop offset="0%" stopColor="#FF8A50" />
          <stop offset="48%" stopColor="#EA4C56" />
          <stop offset="100%" stopColor="#9A265E" />
        </linearGradient>
        <radialGradient id={bloomId} cx="25%" cy="15%" r="65%">
          <stop offset="0%" stopColor="#FFD48A" stopOpacity="0.45" />
          <stop offset="55%" stopColor="#FF7849" stopOpacity="0.06" />
          <stop offset="100%" stopColor="#9A265E" stopOpacity="0" />
        </radialGradient>
        <linearGradient id={glassId} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stopColor="#FFFFFF" />
          <stop offset="100%" stopColor="#FFFFFF" />
        </linearGradient>
        <linearGradient id={rimId} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stopColor="#FFFFFF" stopOpacity="0.44" />
          <stop offset="40%" stopColor="#FFFFFF" stopOpacity="0.08" />
          <stop offset="100%" stopColor="#4A0922" stopOpacity="0.26" />
        </linearGradient>
      </defs>

      <path d={SQUIRCLE_128} fill={`url(#${bgId})`} />
      <g clipPath={`url(#${clipId})`}>
        <path d={SQUIRCLE_128} fill={`url(#${bloomId})`} />
        <g transform="translate(-8.0777 -8.0777) scale(0.140777)" opacity="0.97">
          <rect x="240" y="330" width="66" height="364" rx="20" fill="#FFFFFF" />
          <rect x="276" y="480" width="214" height="62" rx="14" fill="#FFFFFF" />
          <rect x="458" y="330" width="66" height="364" rx="20" fill="#FFFFFF" />
          <path
            fillRule="evenodd"
            fill="#FFFFFF"
            d="M 560 330 L 664 330 C 736 330 784 374 784 438 C 784 502 736 546 664 546 L 560 546 Z M 626 394 L 660 394 C 696 394 718 412 718 438 C 718 464 696 482 660 482 L 626 482 Z"
          />
          <rect x="560" y="330" width="66" height="364" rx="20" fill="#FFFFFF" />
          <path
            d="M 672 524 L 758 661"
            stroke="#FFFFFF"
            strokeWidth="66"
            strokeLinecap="round"
          />
          <circle cx="670" cy="438" r="18" fill="#FFFFFF" />
        </g>
        <path d={SQUIRCLE_128_INNER} fill="none" stroke={`url(#${rimId})`} strokeWidth="1.5" />
      </g>
    </svg>
  );
}

export function IconPhotos() {
  return (
    <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
      <rect x="3" y="4" width="18" height="16" rx="3" />
      <circle cx="8.5" cy="9.5" r="1.5" />
      <path d="M21 15.5l-4.8-4.8a1.5 1.5 0 0 0-2.1 0L6 19" />
    </svg>
  );
}

export function IconCopy() {
  return (
    <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
      <rect x="9" y="9" width="12" height="12" rx="2.5" />
      <path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1" />
    </svg>
  );
}

export function IconDrive() {
  return (
    <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
      <rect x="2" y="13" width="20" height="7" rx="2" />
      <path d="M5.5 13L7.8 6.5A2 2 0 0 1 9.7 5h4.6a2 2 0 0 1 1.9 1.5L18.5 13" />
      <circle cx="17.5" cy="16.5" r="1" fill="currentColor" stroke="none" />
    </svg>
  );
}

export function IconSync() {
  return (
    <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
      <path d="M21 12a9 9 0 0 1-15.4 6.4L3 16" />
      <path d="M3 12a9 9 0 0 1 15.4-6.4L21 8" />
      <path d="M21 3v5h-5" />
      <path d="M3 21v-5h5" />
    </svg>
  );
}

export function IconUsers() {
  return (
    <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
      <circle cx="9" cy="8" r="3.5" />
      <path d="M2.5 20a6.5 6.5 0 0 1 13 0" />
      <circle cx="17" cy="9.5" r="2.5" />
      <path d="M17.5 14.5a4.5 4.5 0 0 1 4 4.5" />
    </svg>
  );
}

export function IconPlus() {
  return (
    <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round">
      <path d="M12 5v14M5 12h14" />
    </svg>
  );
}

export function IconRefresh() {
  return (
    <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round">
      <path d="M20 11a8 8 0 1 0 2 5.3" />
      <path d="M20 4v7h-7" />
    </svg>
  );
}

export function IconSettings() {
  return (
    <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
      <circle cx="12" cy="12" r="3" />
      <path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09a1.65 1.65 0 0 0-1-1.51 1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09a1.65 1.65 0 0 0 1.51-1 1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33h.01a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51h.01a1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82v.01a1.65 1.65 0 0 0 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z" />
    </svg>
  );
}

export function IconShield() {
  return (
    <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
      <path d="M12 3l7 3v5c0 5-3.2 8.7-7 10-3.8-1.3-7-5-7-10V6l7-3z" />
      <path d="M9.5 12l1.8 1.8 3.7-3.8" />
    </svg>
  );
}

export function IconStack() {
  return (
    <svg width="12" height="12" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M5 2.2h6" />
      <path d="M3.5 4.5h9" />
      <rect x="2" y="6.8" width="12" height="7.2" rx="1.6" />
    </svg>
  );
}

export function IconSparkles() {
  return (
    <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
      <path d="M11 3.5L12.8 8.7L18 10.5L12.8 12.3L11 17.5L9.2 12.3L4 10.5L9.2 8.7L11 3.5Z" />
      <path d="M18.5 3.5v3M20 5h-3" />
      <path d="M18 15.5v4M20 17.5h-4" />
    </svg>
  );
}

export function IconTag() {
  return (
    <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
      <path d="M20.59 13.41l-7.17 7.17a2 2 0 0 1-2.83 0L2 12V2h10l8.59 8.59a2 2 0 0 1 0 2.82z" />
      <circle cx="7" cy="7" r="1.4" fill="currentColor" stroke="none" />
    </svg>
  );
}

export function IconTerminal() {
  return (
    <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <polyline points="4 17 10 11 4 5" />
      <line x1="12" y1="19" x2="20" y2="19" />
    </svg>
  );
}

export function IconExternalLink() {
  return (
    <svg width="12.5" height="12.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M14 5h5v5" />
      <path d="M10 14L19 5" />
      <path d="M19 14v4a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V7a2 2 0 0 1 2-2h4" />
    </svg>
  );
}

export function IconArchiveCheck() {
  return (
    <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.1" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <rect x="3" y="4" width="18" height="4" rx="1.2" />
      <path d="M5 8v10a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8" />
      <path d="M9.5 14l1.8 1.8 3.7-3.8" />
    </svg>
  );
}

export function IconPlay({ size = 12 }: { size?: number }) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 16 16"
      fill="currentColor"
      aria-hidden="true"
    >
      <path d="M4.2 2.9a.9.9 0 0 1 1.36-.77l8.2 4.88a.9.9 0 0 1 0 1.54l-8.2 4.88a.9.9 0 0 1-1.36-.77V2.9Z" />
    </svg>
  );
}

export function IconPhone({ size = 12 }: { size?: number }) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="2"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      <rect x="6" y="2.5" width="12" height="19" rx="2.6" />
      <line x1="10.5" y1="18" x2="13.5" y2="18" />
    </svg>
  );
}

export function IconFolder({ size = 12 }: { size?: number }) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="2"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      <path d="M3 6.5A2.5 2.5 0 0 1 5.5 4h4l2 2.2H18.5A2.5 2.5 0 0 1 21 8.7v8.8a2.5 2.5 0 0 1-2.5 2.5h-13A2.5 2.5 0 0 1 3 17.5V6.5Z" />
    </svg>
  );
}

export function IconCloud({ size = 12 }: { size?: number }) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="2"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      <path d="M6.5 19h10.8a4.2 4.2 0 0 0 .5-8.37A5.8 5.8 0 0 0 6.7 8.4 4.3 4.3 0 0 0 6.5 19Z" />
    </svg>
  );
}

export function IconApplePhotos({ size = 12 }: { size?: number }) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="2"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      <rect x="3" y="4" width="18" height="16" rx="3" />
      <circle cx="8.5" cy="9.5" r="1.4" />
      <path d="M21 15.5l-4.6-4.6a1.5 1.5 0 0 0-2.1 0L6 19" />
    </svg>
  );
}

export function SourceKindIcon({ kind, size = 11 }: { kind: SourceIconKind; size?: number }) {
  switch (kind) {
    case "mobile":
      return <IconPhone size={size} />;
    case "apple":
      return <IconApplePhotos size={size} />;
    case "cloud":
      return <IconCloud size={size} />;
    default:
      return <IconFolder size={size} />;
  }
}
