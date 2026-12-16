import { useCallback, useEffect, useRef, useState } from "react";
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
  const [attempt, setAttempt] = useState(0);
  const permissionsWithheld = useRef(false);
  const confirmedSnapshot = useRef({ uid: null, roles: null, graceEligible: false, graceDeadline: null, graceExpired: false });

  useEffect(() => {
    if (!uid) {
      confirmedSnapshot.current = { uid: null, roles: null, graceEligible: false, graceDeadline: null, graceExpired: false };
      setState({ uid: null, roles: {}, status: loading ? "loading" : "anonymous", errorMessage: null });
      return undefined;
    }

    if (confirmedSnapshot.current.uid !== uid) {
      confirmedSnapshot.current = { uid, roles: null, graceEligible: false, graceDeadline: null, graceExpired: false };
    }

    let active = true;
    let graceTimer = null;
    const controller = new AbortController();

    const invalidateImmediate = (message) => {
      if (!active) return;
      if (graceTimer !== null) {
        clearTimeout(graceTimer);
        graceTimer = null;
      }
      confirmedSnapshot.current = { uid, roles: null, graceEligible: false, graceDeadline: null, graceExpired: true };
      setState({ uid, roles: {}, status: "stale", errorMessage: message });
      error_handler?.({ code: "permission_view_invalidation", message });
    };

    const startGrace = (message) => {
      if (!active) return;
      const snapshot = confirmedSnapshot.current;
      const preserved = snapshot.uid === uid && snapshot.graceEligible && !snapshot.graceExpired
        ? snapshot.roles
        : null;

      let deadline = snapshot.graceDeadline;
      if (deadline === null) {
        deadline = Date.now() + 15_000;
        confirmedSnapshot.current = { ...snapshot, graceDeadline: deadline };
      }

      const remaining = deadline - Date.now();
      if (remaining <= 0) {
        confirmedSnapshot.current = { uid, roles: null, graceEligible: false, graceDeadline: null, graceExpired: true };
        setState({ uid, roles: {}, status: "stale", errorMessage: message });
        error_handler?.({ code: "permission_stream_unavailable", message });
        return;
      }

      if (preserved) {
        setState((previous) => ({
          uid,
          roles: preserved,
          status: previous.uid === uid && previous.status === "stale" ? "stale" : "ready",
          errorMessage: previous.uid === uid && previous.status === "stale" ? message : null,
        }));
      }

      if (graceTimer !== null) return;
      graceTimer = setTimeout(() => {
        graceTimer = null;
        if (!active) return;
        confirmedSnapshot.current = { uid, roles: null, graceEligible: false, graceDeadline: null, graceExpired: true };
        setState({ uid, roles: {}, status: "stale", errorMessage: message });
        error_handler?.({ code: "permission_stream_unavailable", message });
      }, remaining);
    };

    const preserved = !permissionsWithheld.current && confirmedSnapshot.current.uid === uid && confirmedSnapshot.current.graceEligible
      ? confirmedSnapshot.current.roles
      : null;
    setState((previous) => {
      if (previous.uid === uid && previous.status === "stale") {
        return { uid, roles: {}, status: "stale", errorMessage: previous.errorMessage };
      }
      return {
        uid,
        roles: preserved || {},
        status: preserved ? "ready" : "loading",
        errorMessage: null,
      };
    });

    const onForeground = () => {
      if (!active) return;
      permissionsWithheld.current = true;
      controller.abort();
      setAttempt((count) => count + 1);
    };
    const onVisibilityChange = () => {
      if (document.visibilityState === "hidden") {
        permissionsWithheld.current = true;
        controller.abort();
        setState({ uid, roles: {}, status: "loading", errorMessage: null });
        return;
      }
      if (document.visibilityState === "visible") onForeground();
    };

    document.addEventListener("visibilitychange", onVisibilityChange);
    window.addEventListener("pageshow", onForeground);

    void streamLastOrders("/api/permissions/stream", {
      signal: controller.signal,
      onmessage(event) {
        if (!active || controller.signal.aborted) return;
        if (event.event === "view_reset") {
          invalidateImmediate("Permissions are refreshing. Privileged controls are disabled until they are current.");
          return;
        }
        if (event.event !== "permissions") return;
        const permissions = parsePermissions(event.data);
        if (!permissions) {
          invalidateImmediate("Last Orders returned an invalid permission snapshot.");
          return;
        }
        if (graceTimer !== null) {
          clearTimeout(graceTimer);
          graceTimer = null;
        }
        permissionsWithheld.current = false;
        confirmedSnapshot.current = { uid, roles: permissions, graceEligible: true, graceDeadline: null, graceExpired: false };
        setState({ uid, roles: permissions, status: "ready", errorMessage: null });
        error_handler?.(null);
      },
      onerror() {
        startGrace("Permission updates are temporarily unavailable. Privileged controls are suspended while they recover.");
        return 1000;
      },
      onclose() {
        if (!active || controller.signal.aborted) return;
        startGrace("The permission stream ended. Privileged controls are suspended while it reconnects.");
      },
    }).catch((error) => {
      if (!active || controller.signal.aborted) return;
      startGrace(error?.message || "Unable to connect to the Last Orders permission stream.");
    });

    return () => {
      active = false;
      if (graceTimer !== null) clearTimeout(graceTimer);
      controller.abort();
      document.removeEventListener("visibilitychange", onVisibilityChange);
      window.removeEventListener("pageshow", onForeground);
    };
  }, [uid, loading, error_handler, attempt]);

  const retry = useCallback(() => {
    setAttempt((count) => count + 1);
  }, []);

  if (!uid) {
    return { roles: {}, status: loading ? "loading" : "anonymous", errorMessage: null, retry };
  }
  if (state.uid !== uid) {
    return { roles: {}, status: "loading", errorMessage: null, retry };
  }
  return { roles: state.roles, status: state.status, errorMessage: state.errorMessage, retry };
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
