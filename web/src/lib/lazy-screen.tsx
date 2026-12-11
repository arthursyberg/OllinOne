import * as React from "react";

import { LoadFailed } from "@/components/load-failed";

/**
 * lazyScreen is the component called name in the module load fetches, fetched
 * when it is first shown. That fails without a connection, and on a page
 * left open while the Hub moved to a newer Release, whose files have other
 * names: loading the page again puts both right.
 */
export function lazyScreen<K extends string>(load: () => Promise<Record<K, React.ComponentType>>, name: K) {
  return React.lazy(() =>
    load().then(
      (module) => ({ default: module[name] }),
      () => ({ default: NotFetched }),
    ),
  );
}

function NotFetched() {
  return (
    <div className="p-4">
      <LoadFailed
        message="This screen could not be loaded. The Hub may have been updated since you opened this page."
        retry={() => location.reload()}
      />
    </div>
  );
}
