Feature: Cancel of a released vendor group is passed on to the vendor
  With the vendor cancel handshake on (VENDOR_CANCEL_HANDSHAKE, ADR 0023), the cancel of a RELEASED
  group whose purchase order a vendor node holds is not decided here at once: the group stays
  RELEASED and the request goes to the vendor. The vendor's answer decides it: an acceptance or a
  cancel refusal (PurchaseOrderCancelRefused) locks the group and refuses the cancel, a vendor
  cancel (PurchaseOrderCancelled), a rejection or an expiry cancels it without a new search, and
  no answer within the answer timeout (15 minutes by default) grants it. The binary ships with the
  handshake on (ADR 0024); these scenarios switch it on because the world starts with it off, so
  that fulfilment.feature keeps pinning the immediate cancel.

  Background:
    Given a network with vendor nodes "fc-a" and "fc-b" that both reach the delivery station "ds-1"
    And the vendor cancel handshake is on
    And order "ord-1" is placed with a NEXT_DAY group of 2 units of "cat-1"
    And I release the assignment of "ord-1" group 1

  Scenario: The cancel of a released vendor group is passed on to the vendor
    When the customer cancels group 1 of order "ord-1"
    Then the last command published "FulfillmentCancelRequested"
    And the last "FulfillmentCancelRequested" event has "ReleaseNo" "1"
    And the assignment of "ord-1" group 1 is "RELEASED"

  Scenario: An acceptance after the cancel request locks the group and refuses the cancel
    Given the customer cancels group 1 of order "ord-1"
    When the node accepts release 1
    Then the last command published "FulfillmentLocked, FulfillmentCancelRefused"
    And the last "FulfillmentCancelRefused" event has "Reason" "CANCEL_AFTER_ACKNOWLEDGEMENT"
    And the assignment of "ord-1" group 1 is "LOCKED"

  Scenario: A vendor rejection while the request is pending completes the cancel without a new search
    Given the customer cancels group 1 of order "ord-1"
    When the node rejects release 1 with the reason code "OUT_OF_STOCK"
    Then the last command published "FulfillmentCancelled"
    And the assignment of "ord-1" group 1 is "CANCELLED"

  Scenario: The vendor's cancel completes the requested cancel with the request's reason, once
    Given the customer cancels group 1 of order "ord-1"
    When the vendor cancels the purchase order of release 1 as event "po-cancelled-1"
    Then the last command published "FulfillmentCancelled"
    And the last "FulfillmentCancelled" event has "Reason" "UNSPECIFIED"
    And the assignment of "ord-1" group 1 is "CANCELLED"
    When the vendor cancels the purchase order of release 1 as event "po-cancelled-1"
    Then the last command published nothing
    When the vendor cancels the purchase order of release 1 as event "po-cancelled-2"
    Then the last command published nothing
    And the assignment of "ord-1" group 1 is "CANCELLED"

  Scenario: The vendor's refusal locks the group and refuses the cancel, once
    Given the customer cancels group 1 of order "ord-1"
    When the vendor refuses to cancel the purchase order of release 1 as event "po-refused-1"
    Then the last command published "FulfillmentLocked, FulfillmentCancelRefused"
    And the last "FulfillmentCancelRefused" event has "Reason" "CANCEL_AFTER_ACKNOWLEDGEMENT"
    And the assignment of "ord-1" group 1 is "LOCKED"
    When the vendor refuses to cancel the purchase order of release 1 as event "po-refused-1"
    Then the last command published nothing
    When the vendor refuses to cancel the purchase order of release 1 as event "po-refused-2"
    Then the last command published nothing
    And the assignment of "ord-1" group 1 is "LOCKED"

  Scenario: The vendor's refusal after its acceptance adds nothing
    Given the customer cancels group 1 of order "ord-1"
    And the node accepts release 1
    When the vendor refuses to cancel the purchase order of release 1 as event "po-refused-1"
    Then the last command published nothing
    And the assignment of "ord-1" group 1 is "LOCKED"

  Scenario: An answer without a pending request on that release changes nothing
    When the vendor cancels the purchase order of release 1 as event "po-cancelled-1"
    Then the last command published nothing
    And the assignment of "ord-1" group 1 is "RELEASED"
    Given the customer cancels group 1 of order "ord-1"
    When the vendor cancels the purchase order of release 2 as event "po-cancelled-2"
    Then the last command published nothing
    And the assignment of "ord-1" group 1 is "RELEASED"

  Scenario: An unanswered request is granted after the answer timeout
    Given the customer cancels group 1 of order "ord-1"
    And the clock is advanced by 14 minutes
    When the sweep runs
    Then the last command published nothing
    And the assignment of "ord-1" group 1 is "RELEASED"
    When the clock is advanced by 2 minutes
    And the sweep runs
    Then the last command published "FulfillmentCancelled"
    And the assignment of "ord-1" group 1 is "CANCELLED"
