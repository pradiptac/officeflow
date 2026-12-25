import Link from "next/link";
import styles from "./page.module.css";

export default function NotFound() {
  return (
    <main className={styles.page}>
      <h1>Page not found</h1>
      <p className={styles.detail}>
        The address may be wrong, or the page was removed. <Link href="/">Go to the start page</Link>
      </p>
    </main>
  );
}
