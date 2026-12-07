"use client";

import Image from "next/image";
import { useState } from "react";

import { initialsFor, normalizeHandle } from "../utils/githubHandles";
import styles from "./GitHubIdentityCard.module.css";

type GitHubIdentityCardProps = {
  name: string;
  handle?: string | null;
  maintainerId?: number | null;
};

const AVATAR_COLORS = ["#0f766e", "#0369a1", "#7c3aed", "#b45309", "#be123c", "#15803d", "#6d28d9", "#c2410c"];

function avatarColor(seed: string) {
  let hash = 0;
  for (let i = 0; i < seed.length; i++) hash = seed.charCodeAt(i) + ((hash << 5) - hash);
  return AVATAR_COLORS[Math.abs(hash) % AVATAR_COLORS.length];
}

function GitHubMark() {
  return (
    <svg className={styles.githubMark} viewBox="0 0 16 16" width="14" height="14" aria-hidden="true" focusable="false">
      <path
        fill="currentColor"
        d="M8 0C3.58 0 0 3.58 0 8c0 3.54 2.29 6.53 5.47 7.59.4.07.55-.17.55-.38 0-.19-.01-.82-.01-1.49-2.01.37-2.53-.49-2.69-.94-.09-.23-.48-.94-.82-1.13-.28-.15-.68-.52-.01-.53.63-.01 1.08.58 1.23.82.72 1.21 1.87.87 2.33.66.07-.52.28-.87.51-1.07-1.78-.2-3.64-.89-3.64-3.95 0-.87.31-1.59.82-2.15-.08-.2-.36-1.02.08-2.12 0 0 .67-.21 2.2.82.64-.18 1.32-.27 2-.27s1.36.09 2 .27c1.53-1.04 2.2-.82 2.2-.82.44 1.1.16 1.92.08 2.12.51.56.82 1.27.82 2.15 0 3.07-1.87 3.75-3.65 3.95.29.25.54.73.54 1.48 0 1.07-.01 1.93-.01 2.2 0 .21.15.46.55.38A8.01 8.01 0 0 0 16 8c0-4.42-3.58-8-8-8Z"
      />
    </svg>
  );
}

// GitHubIdentityCard shows a person by their GitHub identity: photo (initials
// when there is none), real name, the @handle linking to their maintainer-d
// record, and a small GitHub icon linking to their GitHub page.
export default function GitHubIdentityCard({ name, handle, maintainerId }: GitHubIdentityCardProps) {
  const bare = normalizeHandle(handle);
  const [erroredHandle, setErroredHandle] = useState<string | null>(null);
  const showPhoto = bare !== "" && erroredHandle !== bare;
  const displayName = name.trim() || (bare ? `@${bare}` : "Unknown");

  return (
    <div className={styles.card} data-testid="github-identity-card">
      {showPhoto ? (
        <Image
          className={styles.photo}
          src={`https://github.com/${bare}.png?size=64`}
          alt=""
          width={32}
          height={32}
          onError={() => setErroredHandle(bare)}
        />
      ) : (
        <span className={styles.initials} style={{ background: avatarColor(displayName) }} aria-hidden="true">
          {initialsFor(name, bare)}
        </span>
      )}
      <span className={styles.text}>
        <span className={styles.name}>{displayName}</span>
        {bare ? (
          <span className={styles.links}>
            {maintainerId ? (
              <a className={styles.handle} href={`/maintainers/${maintainerId}`}>
                @{bare}
              </a>
            ) : (
              <span className={styles.handlePlain}>@{bare}</span>
            )}
            <a
              className={styles.githubLink}
              href={`https://github.com/${bare}`}
              target="_blank"
              rel="noopener noreferrer"
              aria-label={`${displayName} on GitHub`}
              title={`${displayName} on GitHub`}
            >
              <GitHubMark />
            </a>
          </span>
        ) : (
          <span className={styles.noHandle}>No GitHub handle</span>
        )}
      </span>
    </div>
  );
}
