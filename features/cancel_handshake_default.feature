Feature: The vendor cancel handshake at its default configuration
  The binary ships with the vendor cancel handshake on and a 15-minute answer timeout (ADR 0024).
  These scenarios take both from the defaults cmd/api starts from instead of switching them on,
  so a changed default shows up here; cancel_handshake.feature keeps switching the handshake on
  explicitly and fulfilment.feature keeps pinning the immediate cancel.

  Background:
    Given a network with vendor nodes "fc-a" and "fc-b" that both reach the delivery station "ds-1"
    And the vendor cancel handshake has its default configuration
    And order "ord-1" is placed with a NEXT_DAY group of 2 units of "cat-1"
    And I release the assignment of "ord-1" group 1

  Scenario: By default the cancel of a released vendor group waits for the vendor until the answer timeout
    When the customer cancels group 1 of order "ord-1"
    Then the last command published "FulfillmentCancelRequested"
    And the assignment of "ord-1" group 1 is "RELEASED"
    When the clock is advanced by 14 minutes
    And the sweep runs
    Then the last command published nothing
    And the assignment of "ord-1" group 1 is "RELEASED"
    When the clock is advanced by 2 minutes
    And the sweep runs
    Then the last command published "FulfillmentCancelled"
    And the assignment of "ord-1" group 1 is "CANCELLED"
