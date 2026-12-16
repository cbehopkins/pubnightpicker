@last_orders
Feature: Temporary idle network measurement
  Scenario: Measure idle Active Polls and Current Meets traffic
    Given a fresh emulator database has been bootstrapped with the journey admin
    And an idle measurement Meet references one isolated Venue
    When I log in as the journey admin
    And I open the Pub Night Picker homepage
    And I measure Active Polls and Current Meets for 5 minutes
    Then the idle measurement report is recorded
