# Backend Support for Unlocated Venues

Last Orders intentionally permits Venue records without a Location, including after the Location rollout. This is a backend-specific allowance, not a change to product/domain requirements; CDD-0024 remains unchanged. An unlocated Venue does not reserve a Location-scoped name, and assigning it to a Location still enforces that Location's name uniqueness.
