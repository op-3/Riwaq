/** Someone who was invited by address alone has no name until they accept. */
export const fullName = (p: { firstName: string; lastName: string; email: string }) => `${p.firstName} ${p.lastName}`.trim() || p.email;
