data "zendesk_users" "admins" {
  role = "admin"
}

# Admins without two-factor authentication.
output "admins_without_2fa" {
  value = [
    for u in data.zendesk_users.admins.users : u.email
    if u.active && !u.suspended && u.two_factor_auth_enabled != true
  ]
}
