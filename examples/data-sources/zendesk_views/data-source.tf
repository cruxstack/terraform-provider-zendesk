data "zendesk_views" "all" {}

output "active_view_ids" {
  value = {
    for v in data.zendesk_views.all.views : v.title => v.id if v.active
  }
}
