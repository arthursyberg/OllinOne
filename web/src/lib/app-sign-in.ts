// Which screen /app-sign-in shows, worked out from who is signed in and what
// the Hub says about the sign-in request. No imports but types, so
// `node --test` runs it as it is.
import type { AppSignInQuestion } from "../api";

/** AppSignInRequest is how far a sign-in that an App or a Sister App started has come. */
export type AppSignInRequest =
  | { state: "loading" }
  | { state: "failed"; message: string }
  /** Unknown, too old, already used, or started in another browser. */
  | { state: "expired" }
  /** refused is the User an Admin restricted out of the App, if the Hub said so. */
  | { state: "open"; question: AppSignInQuestion; refused?: string }
  /** redirect is where the Hub sends the browser: a phone's holds a one-time code. */
  | { state: "approved"; question: AppSignInQuestion; redirect: string };

/**
 * AppSignInScreen is a screen of /app-sign-in, with what it shows: "ask" is
 * the question whether to sign a phone in, "return" leads back to its app,
 * and "continue" sends the browser on to an App, which needs no question.
 */
export type AppSignInScreen =
  | { show: "loading" }
  | { show: "failed"; message: string }
  | { show: "expired" }
  | { show: "sign-in" | "continue"; question: AppSignInQuestion }
  | { show: "ask" | "refused"; question: AppSignInQuestion; username: string }
  | { show: "return"; question: AppSignInQuestion; redirect: string };

/** appSignInScreen is the screen for a browser signed in as username, or null for signed out. */
export function appSignInScreen(request: AppSignInRequest, username: string | null): AppSignInScreen {
  switch (request.state) {
    case "loading":
    case "expired":
      return { show: request.state };
    case "failed":
      return { show: "failed", message: request.message };
    case "approved": {
      const { question, redirect } = request;
      return question.phone ? { show: "return", question, redirect } : { show: "continue", question };
    }
    case "open": {
      const { question } = request;
      if (username === null) return { show: "sign-in", question };
      if (request.refused === username) return { show: "refused", question, username };
      return question.phone ? { show: "ask", question, username } : { show: "continue", question };
    }
  }
}

/**
 * afterError is what becomes of a request when the Hub answers with an
 * error: it is over, or username, who tried to approve it, may not open the
 * App. null is for any other error, which leaves it to try again.
 */
export function afterError(request: AppSignInRequest, username: string | null, code: string): AppSignInRequest | null {
  if (code === "sign_in_request_invalid") return { state: "expired" };
  if (code === "app_not_allowed" && request.state === "open" && username !== null) return { ...request, refused: username };
  return null;
}
