// @ts-check

import { createSlice } from "@reduxjs/toolkit";

/** @typedef {Record<string, true | false | Record<string, boolean> | null | undefined>} RolesMap */

/**
 * @typedef {Object} AuthState
 * @property {string} name
 * @property {string | null} uid
 * @property {boolean} loggedIn
 * @property {string} email
 * @property {RolesMap} roles
 * @property {"loading" | "ready" | "stale" | "anonymous"} rolesStatus
 * @property {string | null} rolesError
 * @property {string | null} photoUrl
 * @property {string | null=} providerPhotoUrl
 * @property {string | null=} customPhotoUrl
 */

/**
 * @typedef {Object} AuthPayload
 * @property {string=} name
 * @property {string | null=} uid
 * @property {string=} email
 * @property {string | null=} photoUrl
 * @property {string | null=} providerPhotoUrl
 * @property {string | null=} customPhotoUrl
 */

/** @type {AuthState} */
const initialState = { name: "", uid: null, loggedIn: false, email: "", roles: {}, rolesStatus: "loading", rolesError: null, photoUrl: null, providerPhotoUrl: null, customPhotoUrl: null };

const authSlice = createSlice({
  name: "auth",
  initialState,
  reducers: {
    /** @param {AuthState} state @param {{ payload: AuthPayload }} action */
    authAdded(state, action) {
      const uid = typeof action.payload.uid === "string" && action.payload.uid.length > 0
        ? action.payload.uid
        : null;
      const sameUser = uid !== null && state.uid === uid;

      state.name = action.payload.name || "";
      state.uid = uid;
      state.loggedIn = uid !== null;
      state.email = action.payload.email || "";
      state.roles = sameUser ? state.roles : {};
      state.rolesStatus = sameUser ? state.rolesStatus : "loading";
      state.rolesError = sameUser ? state.rolesError : null;
      state.photoUrl = action.payload.photoUrl ?? null;
      state.providerPhotoUrl = action.payload.providerPhotoUrl ?? null;
      state.customPhotoUrl = action.payload.customPhotoUrl ?? null;
    },
    /** @param {AuthState} state */
    clearAuth(state) {
      state.name = "";
      state.uid = null;
      state.loggedIn = false;
      state.email = "";
      state.roles = {};
      state.rolesStatus = "anonymous";
      state.rolesError = null;
      state.photoUrl = null;
      state.providerPhotoUrl = null;
      state.customPhotoUrl = null;
    },
    /** @param {AuthState} state @param {{ payload: RolesMap }} action */
    setRoles(state, action) {
      state.roles = action.payload;
    },
    /** @param {AuthState} state @param {{ payload: { status: AuthState["rolesStatus"], error?: string | null } }} action */
    setRolesStatus(state, action) {
      state.rolesStatus = action.payload.status;
      state.rolesError = action.payload.error || null;
    },
  },
});

export const { authAdded, clearAuth, setRoles, setRolesStatus } = authSlice.actions;
export default authSlice.reducer;
