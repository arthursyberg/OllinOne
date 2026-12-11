import * as React from "react";

import { Loading } from "@/components/flow-screen";
import { LoadFailed } from "@/components/load-failed";
import type { Loaded } from "@/lib/use-load";

/** LoadedView shows a load's progress or failure, and children once it is in. */
export function LoadedView<T>({
  value,
  retry,
  children,
}: {
  value: Loaded<T>;
  retry: () => Promise<void>;
  children: (data: T) => React.ReactNode;
}) {
  if (value.state === "loading") return <Loading />;
  if (value.state === "failed") return <LoadFailed message={value.message} retry={() => void retry()} />;
  return <>{children(value.data)}</>;
}
