import { useCallback, useEffect } from "react";
import { useAuthState } from "react-firebase-hooks/auth";
import { auth } from "../firebase";
import { authAdded, clearAuth } from "../store/authSlice";
import { useDispatch } from "react-redux";
import { requestLastOrders } from "../utils/lastOrdersApi";

export default function useSelf() {
    const [user, loading] = useAuthState(auth);
    const dispatch = useDispatch();
    const logInFromAuthUser = useCallback((authUser) => {
        if (!authUser?.uid) {
            return;
        }
        dispatch(authAdded({
            uid: authUser.uid,
            name: authUser.displayName || authUser.email || "",
            email: authUser.email || "",
            photoUrl: authUser.photoURL || null,
            providerPhotoUrl: authUser.photoURL || null,
            customPhotoUrl: null,
        }));
    }, [dispatch]);
    const logInUser = useCallback(async (authUser, cancelled) => {
        try {
            const publicData = await requestLastOrders(
                `/api/users/${encodeURIComponent(authUser.uid)}/public-profile`,
                { method: "GET" },
            );
            if (cancelled() || auth.currentUser?.uid !== authUser.uid) {
                return;
            }
            const providerPhotoUrl = publicData?.photoUrl || authUser.photoURL || null;
            const customPhotoUrl = publicData?.customPhotoUrl || null;
            dispatch(authAdded({
                name: publicData?.name || authUser.displayName || authUser.email || "",
                uid: authUser.uid,
                email: authUser.email || "",
                photoUrl: customPhotoUrl || providerPhotoUrl,
                providerPhotoUrl,
                customPhotoUrl,
            }));
        } catch (err) {
            console.error("Failed to load signed-in public profile", err);
        }
    }, [dispatch]);
    const logOutUser = useCallback(() => {
        dispatch(clearAuth());
    }, [dispatch]);

    useEffect(() => {
        if (loading) return;
        if (!user) {
            logOutUser();
            return;
        }

        // Keep auth/uid available for role-gated UI while the API profile loads.
        logInFromAuthUser(user);

        let cancelled = false;
        void logInUser(user, () => cancelled);
        return () => {
            cancelled = true;
        };
    }, [user, loading, logInFromAuthUser, logInUser, logOutUser]);
};
