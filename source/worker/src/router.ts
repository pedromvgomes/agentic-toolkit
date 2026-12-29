export interface Route {
  method: string;
  path: string;
  handle: (request: Request, env: Env) => Response | Promise<Response>;
}

export function json(
  status: number,
  body: unknown,
  headers: Record<string, string> = {},
): Response {
  return Response.json(body, {
    status,
    headers: { ...headers, "Cache-Control": "no-store" },
  });
}

async function health(_request: Request, env: Env): Promise<Response> {
  try {
    await env.DB.prepare("SELECT 1").run();
  } catch (error) {
    // The answer says nothing about the cause, so the log is its only record.
    console.error("health: database query failed", error);
    return json(503, { status: "unavailable" });
  }
  return json(200, { status: "ok" });
}

export const routes: readonly Route[] = [
  { method: "GET", path: "/health", handle: health },
];

export function route(
  request: Request,
  env: Env,
): Response | Promise<Response> {
  const { pathname } = new URL(request.url);
  const atPath = routes.filter((r) => r.path === pathname);
  if (atPath.length === 0) {
    return json(404, { status: "not_found" });
  }
  const match = atPath.find((r) => r.method === request.method);
  if (!match) {
    const allow = atPath.map((r) => r.method).join(", ");
    return json(405, { status: "method_not_allowed" }, { Allow: allow });
  }
  return match.handle(request, env);
}
