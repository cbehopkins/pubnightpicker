import { useEffect } from "react";
import { useSelector, useDispatch } from "react-redux";
import { userAdded, clearUser, clearStore } from "../store/usersSlice";
import { useAuthState } from "react-firebase-hooks/auth";
import { auth } from "../firebase";
import { streamLastOrders } from "../utils/lastOrdersApi";

/** @typedef {import("../store").RootState} RootState */

export function useUsersSource() {
  const [user, loading] = useAuthState(auth);
  const dispatch = useDispatch();

  useEffect(() => {
    if (loading) {
      return;
    }
    dispatch(clearStore());
    if (!user) return;

    const controller = new AbortController();
    let fatal = false;
    void streamLastOrders("/api/users/public-profiles/stream", {
      signal: controller.signal,
      async onopen(response) {
        if (response.status === 401 || response.status === 403) fatal = true;
        if (!response.ok || !response.headers.get("content-type")?.includes("text/event-stream")) {
          throw new Error(`Public profile stream refused with status ${response.status}`);
        }
      },
      onmessage(message) {
        const payload = JSON.parse(message.data);
        if (message.event === "snapshot") {
          dispatch(clearStore());
          for (const profile of payload.users ?? []) dispatchProfile(dispatch, profile);
        } else if (message.event === "upsert") {
          dispatchProfile(dispatch, payload);
        } else if (message.event === "remove" && typeof payload.uid === "string") {
          dispatch(clearUser({ uid: payload.uid }));
        }
      },
      onclose() {
        throw new Error("Public profile stream closed; reconnecting for a fresh snapshot.");
      },
      onerror(error) {
        if (fatal) throw error;
      },
    }).catch((error) => {
      if (!controller.signal.aborted) {
        console.error("Public profile directory is unavailable:", error);
      }
    });
    return () => controller.abort();
  }, [user, loading, dispatch]);
}

function dispatchProfile(dispatch, profile) {
  if (typeof profile?.uid !== "string") return;
  dispatch(userAdded({
    uid: profile.uid,
    name: profile.name,
    photoUrl: profile.customPhotoUrl || profile.photoUrl,
    votesVisible: profile.votesVisible !== false,
  }));
}

function useUsers() {
  return useSelector(
    /** @param {RootState} state */
    (state) => {
      return state.users;
    }
  );
}
export default useUsers;
