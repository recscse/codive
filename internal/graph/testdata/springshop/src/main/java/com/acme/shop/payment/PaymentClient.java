package com.acme.shop.payment;

public interface PaymentClient {

    void charge(String customerEmail, long amountCents);
}
