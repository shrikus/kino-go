// roleName: a user's role, said short (Settings → Администрирование → Пользователи)
export const roleName = (u: { admin: boolean; guest?: boolean; kids?: boolean }) =>
  u.guest ? 'гость' : u.admin ? 'админ' : u.kids ? 'детский' : 'обычный'
