// Older agentbot endpoints report both validation errors and unavailable
// canvases with code 102. Only the canvas DAO's exact sentinel means denial.
export function isSharedAgentUnavailable(
  status?: number,
  body?: { code?: number; message?: string } | null,
) {
  return (
    [401, 403, 404].includes(status ?? 0) ||
    [401, 403, 404].includes(body?.code ?? 0) ||
    (body?.code === 102 && body.message === 'agent: not found or access denied')
  );
}
