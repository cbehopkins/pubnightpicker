import { useEffect, useState } from "react";
import { requestLastOrders } from "../utils/lastOrdersApi";

/**
 * Fetch a private profile through Last Orders' owner/global-admin boundary.
 * Returns null while unavailable, loading, missing, or after a request error.
 * 
 * @param {string|null} userId - The UID of the user to fetch private data for
 * @returns {Object|null} Private user data (email, notification settings, etc.) or null if not loaded
 */
export default function useUserPrivateData(userId) {
    const [privateData, setPrivateData] = useState(null);

    useEffect(() => {
        const controller = new AbortController();
        let active = true;
        setPrivateData(null);
        if (!userId) {
            return () => controller.abort();
        }

        void requestLastOrders(`/api/users/${encodeURIComponent(userId)}/private-profile`, {
            method: "GET",
            signal: controller.signal,
        }).then((data) => {
            if (active) setPrivateData(data);
        }).catch((error) => {
            if (active) {
                console.error(`Error fetching private profile for user ${userId}:`, error);
                setPrivateData(null);
            }
        });

        return () => {
            active = false;
            controller.abort();
        };
    }, [userId]);

    return privateData;
}
