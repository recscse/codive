package com.acme.shop.order;

import com.acme.shop.common.BaseEntity;
import jakarta.persistence.Entity;
import jakarta.persistence.ManyToOne;

@Entity
public class OrderItem extends BaseEntity {

    @ManyToOne
    private Order order;

    private String sku;

    private long priceCents;

    public void setOrder(Order order) {
        this.order = order;
    }

    public long getPriceCents() {
        return priceCents;
    }
}
