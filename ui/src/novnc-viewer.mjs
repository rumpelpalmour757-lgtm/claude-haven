import { getClientContext } from "./client-context.mjs";

// Waiting for a completed decode costs one request per frame. Limit that tradeoff
// to Windows viewers connected to a local VM. Leave remote connections streaming.
export function paceLocalViewer(context = getClientContext()) {
  return context?.mode === "local" && context.client_platform === "windows" &&
    context.desktop_gateway === true && !context.client_only;
}
