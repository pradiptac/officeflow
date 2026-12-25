import Link from "next/link";
import styles from "@/components/ui.module.css";

export default function NotFound() {
  return (
    <>
      <h1>This does not exist</h1>
      <p className={styles.intro}>It may have been deleted, or you do not have access to it any more. <Link href="/">Go to the start page</Link></p>
    </>
  );
}
