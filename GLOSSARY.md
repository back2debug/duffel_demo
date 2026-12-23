# Flight booking demo

A site where a customer searches for flights, picks extra bags and seats, and books. Flights come from a provider: Duffel, or made-up data.

## Language

**Adult**:
A passenger aged 18 or over on the day of the first flight.

**Child**:
A passenger under 18 who isn't an infant.

**Infant**:
A passenger under 2 on the day of the last flight, travelling on an adult's lap.

**Booking draft**:
The passengers, extra bags and seats a customer has entered for an offer but not yet booked. It becomes a booking once an order is placed.

**Quote**:
The current price of a booking draft, line by line, along with any choices that can't be booked.

**Refusal**:
A booking stopped before an order exists because the total or a choice no longer holds. It comes with a fresh quote.

**Booking**:
The customer's confirmed purchase of an offer for named passengers, with any extra bags and seats.

**Order**:
The provider's record of a booking, created when the provider is asked to place it.
