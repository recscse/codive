package com.acme.shop.payment;

import org.springframework.beans.factory.annotation.Value;
import org.springframework.context.annotation.Profile;
import org.springframework.stereotype.Component;

@Component
@Profile("prod")
public class StripePaymentClient implements PaymentClient {

    @Value("${payment.stripe.api-key}")
    private String apiKey;

    @Override
    public void charge(String customerEmail, long amountCents) {
        // calls the Stripe API
    }
}
