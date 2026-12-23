@last_orders
Feature: Location management
  As a global administrator
  I want to create, edit and tombstone Locations
  So that the Venue catalogue can use stable Location references

  Scenario: Administrator manages Locations
    Given a fresh emulator database has been bootstrapped with the journey admin
    When the journey admin logs in through a separate browser context
    And the admin opens Location management
    And the admin creates Location "Journey Cambridge"
    Then the admin sees Location "Journey Cambridge"
    When the admin edits Location "Journey Cambridge" to "Journey Cambridge Central"
    Then the admin sees Location "Journey Cambridge Central"
    When the admin tombstones Location "Journey Cambridge Central"
    Then the admin does not see Location "Journey Cambridge Central"
    And the admin sees the Location changes in the audit
