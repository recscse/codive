package com.acme.shop.order;

import org.springframework.scheduling.annotation.Scheduled;
import org.springframework.stereotype.Component;

@Component
public class OrderCleanupJob {

    private final OrderRepository orders;

    OrderCleanupJob(OrderRepository orders) {
        this.orders = orders;
    }

    @Scheduled(cron = "0 0 3 * * *")
    public void purge() {
        orders.purgeCancelled();
    }
}
