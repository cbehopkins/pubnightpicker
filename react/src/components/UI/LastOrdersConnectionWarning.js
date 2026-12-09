import { useSyncExternalStore } from "react";
import { getLastOrdersConnection, subscribeLastOrdersConnection } from "../../utils/lastOrdersConnection";

export default function LastOrdersConnectionWarning() {
    const { slowReads, slowWrites } = useSyncExternalStore(subscribeLastOrdersConnection, getLastOrdersConnection);
    if (!slowReads && !slowWrites) return null;

    return (
        <div className="alert alert-warning m-0 rounded-0 border-0 border-bottom py-2 px-3" role="status" aria-live="polite">
            {slowWrites
                ? "A request to Last Orders is taking longer than expected. Any changes may still be saving."
                : "A request to Last Orders is taking longer than expected."}
        </div>
    );
}
