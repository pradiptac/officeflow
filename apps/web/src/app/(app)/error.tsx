"use client";

import { Actions, Intro } from "@/components/ui/text";
import { Button } from "@/components/ui/button";

export default function LoadingFailed({ reset }: { reset: () => void }) {
  return (
    <>
      <h1>This page could not be loaded</h1>
      <Intro>Nothing was changed. Try again, or come back in a few minutes.</Intro>
      <Actions>
        <Button onClick={reset}>Try again</Button>
      </Actions>
    </>
  );
}
