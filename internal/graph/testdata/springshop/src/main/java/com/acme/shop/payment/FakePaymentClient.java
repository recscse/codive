package com.acme.shop.payment;

import org.springframework.context.annotation.Profile;
import org.springframework.stereotype.Component;

@Component
@Profile("dev")
public class FakePaymentClient implements PaymentClient {

    @Override
    public void charge(String customerEmail, long amountCents) {
    }
}
