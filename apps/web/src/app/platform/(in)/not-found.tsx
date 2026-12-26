import Link from "next/link";
import styles from "@/components/ui.module.css";

export default function NotFound() {
  return (
    <>
      <h1>This does not exist</h1>
      <p className={styles.intro}>The address may be wrong. <Link href="/platform/tenants">All organizations</Link></p>
    </>
  );
}
