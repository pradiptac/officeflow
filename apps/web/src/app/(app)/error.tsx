"use client";

import styles from "@/components/ui.module.css";

export default function LoadingFailed({ reset }: { reset: () => void }) {
  return (
    <>
      <h1>This page could not be loaded</h1>
      <p className={styles.intro}>Nothing was changed. Try again, or come back in a few minutes.</p>
      <div className={styles.actions}>
        <button className={styles.primary} onClick={reset}>Try again</button>
      </div>
    </>
  );
}
