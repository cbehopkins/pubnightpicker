import { configureStore } from '@reduxjs/toolkit'
import authReducer from "./authSlice"
import pollsReducer from "./pollsSlice"
import groupReducer from "./groupSlice"
export const store = configureStore({
  reducer: {
    auth: authReducer,
    polls: pollsReducer,
    group: groupReducer,
  }
})

/** @typedef {ReturnType<typeof store.getState>} RootState */
/** @typedef {typeof store.dispatch} AppDispatch */
