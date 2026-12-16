import { useCallback, useEffect, useState } from "react";
import { PERMISSIONS } from "../permissions";
import { requestLastOrders, streamLastOrders } from "../utils/lastOrdersApi";

const requiredPermissions = ["admin", ...Object.values(PERMISSIONS)];

function parsePermissions(data) {
  let payload;
  try {
    payload = JSON.parse(data);
  } catch {
    return null;
  }

  const permissions = payload?.permissions;
  if (!permissions || typeof permissions !== "object" || Array.isArray(permissions)) {
    return null;
  }
  if (requiredPermissions.some((permission) => typeof permissions[permission] !== "boolean")) {
    return null;
  }
  if (Object.values(permissions).some((value) => typeof value !== "boolean")) {
    return null;
  }
  return permissions;
}

function parseExplicitGrants(payload) {
  const grants = payload?.grants;
  if (!grants || typeof grants !== "object" || Array.isArray(grants)) {
    throw new Error("Last Orders returned invalid role grants.");
  }
  return Object.fromEntries(Object.entries(grants).map(([role, members]) => {
    if (!members || typeof members !== "object" || Array.isArray(members)) {
      throw new Error("Last Orders returned invalid role grants.");
    }
    return [role, Object.fromEntries(Object.entries(members).filter(([, value]) => value === true))];
  }));
}

function useRoles(user, loading, error_handler = null) {
  const uid = !loading && typeof user?.uid === "string" && user.uid.length > 0 ? user.uid : null;
  const [state, setState] = useState({ uid: null, roles: {}, status: "loading", errorMessage: null });

  useEffect(() => {
    if (!uid) {
      setState({ uid: null, roles: {}, status: loading ? "loading" : "anonymous", errorMessage: null });
      return undefined;
    }

    let active = true;
    const controller = new AbortController();
    const onVisibilityChange = () => {
      if (!active) return;
      if (typeof document !== "undefined" && document.visibilityState === "hidden") {
        setState({ uid, roles: {}, status: "loading", errorMessage: null });
      }
    };
    if (typeof document !== "undefined") document.addEventListener("visibilitychange", onVisibilityChange);
    const markStale = (message) => {
      if (!active) return;
      setState({ uid, roles: {}, status: "stale", errorMessage: message });
      error_handler?.({ code: "permission_stream_unavailable", message });
    };

    setState((previous) => ({
      uid,
      roles: {},
      status: previous.uid === uid && previous.status === "stale" ? "stale" : "loading",
      errorMessage: null,
    }));

    void streamLastOrders("/api/permissions/stream", {
      signal: controller.signal,
      onmessage(event) {
        if (!active) return;
        if (event.event === "view_reset") {
          markStale("Permissions are refreshing. Privileged controls are disabled until they are current.");
          return;
        }
        if (event.event !== "permissions") return;
        const permissions = parsePermissions(event.data);
        if (!permissions) {
          markStale("Last Orders returned an invalid permission snapshot.");
          return;
        }
        setState({ uid, roles: permissions, status: "ready", errorMessage: null });
        error_handler?.(null);
      },
      onerror() {
        markStale("Permission updates are temporarily unavailable. Privileged controls are disabled until the stream recovers.");
        return 1000;
      },
      onclose() {
        if (!active) return;
        markStale("The permission stream ended. Privileged controls are disabled until it reconnects.");
        throw new Error("Last Orders permission stream ended");
      },
    }).catch((error) => {
      if (!active || controller.signal.aborted) return;
      markStale(error?.message || "Unable to connect to the Last Orders permission stream.");
    });

    return () => {
      active = false;
      controller.abort();
      if (typeof document !== "undefined") document.removeEventListener("visibilitychange", onVisibilityChange);
    };
  }, [uid, loading, error_handler]);

  if (!uid) {
    return { roles: {}, status: loading ? "loading" : "anonymous", errorMessage: null };
  }
  if (state.uid !== uid) {
    return { roles: {}, status: "loading", errorMessage: null };
  }
  return { roles: state.roles, status: state.status, errorMessage: state.errorMessage };
}

export default useRoles;

export function useAllRoles() {
  const [state, setState] = useState({ roles: {}, loading: true, errorMessage: null });
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    const controller = new AbortController();
    let active = true;
    setState((previous) => ({ ...previous, loading: true, errorMessage: null }));
    void requestLastOrders("/api/admin/roles", { method: "GET", signal: controller.signal })
      .then((payload) => {
        if (active) setState({ roles: parseExplicitGrants(payload), loading: false, errorMessage: null });
      })
      .catch((error) => {
        if (active) {
          setState({
            roles: {},
            loading: false,
            errorMessage: error?.message || "Unable to load explicit role grants.",
          });
        }
      });
    return () => {
      active = false;
      controller.abort();
    };
  }, [attempt]);

  const setRoleGrant = useCallback(async (role, uid, granted) => {
    const path = `/api/admin/roles/${encodeURIComponent(role)}/members/${encodeURIComponent(uid)}`;
    await requestLastOrders(path, { method: granted ? "PUT" : "DELETE" });
    setState((previous) => {
      const members = { ...(previous.roles[role] || {}) };
      if (granted) members[uid] = true;
      else delete members[uid];
      return { ...previous, roles: { ...previous.roles, [role]: members } };
    });
  }, []);

  return {
    ...state,
    setRoleGrant,
    retry: () => setAttempt((value) => value + 1),
  };
}
